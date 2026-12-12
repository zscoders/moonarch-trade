package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"moonarch-backend/internal/execution"
	"moonarch-backend/internal/httpapi"
	"moonarch-backend/internal/market"
	"moonarch-backend/internal/workspace"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "sol-signal" {
		if err := solSignal(); err != nil {
			slog.Error("SOL signal unavailable", "error", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) >= 2 && os.Args[1] == "check-phantom-keeper" {
		if len(os.Args) != 4 || os.Getenv("MOONARCH_VAULT_ENABLED") != "true" || os.Getenv("JUPITER_API_KEY") == "" {
			slog.Error("Keeper check requires the program and keeper addresses, an enabled keeper, and JUPITER_API_KEY")
			os.Exit(1)
		}
		v, err := execution.VaultFromEnv(true)
		if err != nil || v == nil || v.Program.String() != os.Args[2] || v.Keeper.String() != os.Args[3] {
			slog.Error("Check the configured program, keeper public key and mounted keeper file")
			os.Exit(1)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err = v.CheckKeeper(ctx)
		cancel()
		if err != nil {
			slog.Error("Keeper preflight failed", "error", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "check-google-config" {
		if _, err := httpapi.GoogleAuthFromEnv(nil); err != nil {
			slog.Error("Invalid Google login configuration", "error", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		slog.Error("API stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	if setting := os.Getenv("MOONARCH_LIVE_ENABLED"); setting != "" && setting != "false" {
		return errors.New("this build requires live execution disabled")
	}
	screenInterval := 5 * time.Second
	if value := os.Getenv("MOONARCH_SCREEN_INTERVAL"); value != "" {
		var err error
		screenInterval, err = time.ParseDuration(value)
		if err != nil || screenInterval < 5*time.Second {
			return errors.New("MOONARCH_SCREEN_INTERVAL requires a duration of at least 5s")
		}
	}
	queueWorkers := 2
	if value := os.Getenv("MOONARCH_SCREEN_QUEUE_WORKERS"); value != "" {
		var err error
		queueWorkers, err = strconv.Atoi(value)
		if err != nil || queueWorkers < 0 || queueWorkers > 2 {
			return errors.New("MOONARCH_SCREEN_QUEUE_WORKERS must be 0, 1 or 2")
		}
	}
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return errors.New("DATABASE_URL required")
	}
	db, err := sql.Open("pgx", url)
	if err != nil {
		return errors.New("invalid database configuration")
	}
	defer db.Close()
	// Each queue worker holds a claim and can read holder history on a second connection.
	db.SetMaxOpenConns(8 + 2*queueWorkers)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Schema upgrades during a release have their own maintenance window.
	// A routine API restart still uses the shorter readiness deadline.
	migrateOnly := len(os.Args) == 2 && os.Args[1] == "migrate"
	setupTimeout := 30 * time.Second
	if migrateOnly {
		setupTimeout = 5 * time.Minute
	}
	setup, cancel := context.WithTimeout(ctx, setupTimeout)
	if len(os.Args) == 2 && os.Args[1] == "schema-status" {
		defer cancel()
		pending, err := workspace.MigrationsPending(setup, db)
		if err != nil {
			return errors.New("could not check pending database migrations")
		}
		if pending {
			fmt.Println("pending")
		} else {
			fmt.Println("current")
		}
		return nil
	}
	err = workspace.Migrate(setup, db)
	timedOut := errors.Is(setup.Err(), context.DeadlineExceeded)
	cancel()
	if err != nil {
		if timedOut {
			return fmt.Errorf("database migration exceeded %s; check PostgreSQL locks", setupTimeout)
		}
		var state interface{ SQLState() string }
		if errors.As(err, &state) {
			return fmt.Errorf("database migration failed with SQLSTATE %s", state.SQLState())
		}
		return errors.New("database initialization failed; check database availability and schema permissions")
	}
	if migrateOnly {
		return nil
	}
	store := workspace.Store{DB: db}
	key, err := controlKey()
	if err != nil {
		return err
	}
	auth, err := httpapi.GoogleAuthFromEnv(store)
	if err != nil {
		return err
	}
	vault, vaultErr := execution.VaultFromEnv(false)
	var keeper *execution.VaultMarket
	if os.Getenv("MOONARCH_VAULT_ENABLED") == "true" && vaultErr == nil {
		keeper, vaultErr = execution.VaultFromEnv(true)
		if keeper == nil && vaultErr == nil {
			vaultErr = errors.New("missing vault program")
		}
	}
	if vaultErr != nil {
		slog.Error("Vault trading unavailable", "error", vaultErr)
	}

	addr := os.Getenv("MOONARCH_LISTEN")
	if addr == "" {
		addr = "127.0.0.1:8180"
	}
	client := &http.Client{Timeout: 6 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	solana, err := market.NewSolanaFeed(client, os.Getenv("MOONARCH_SOLANA_RPC_URL"), os.Getenv("HELIUS_API_KEY"))
	if err != nil {
		return err
	}
	server := httpapi.NewWithVault(store, key, auth, vault, keeper != nil, solana)
	dexClient := &http.Client{Timeout: 18 * time.Second, CheckRedirect: client.CheckRedirect}
	reader := market.Reader{Client: dexClient}
	jupiter := market.Jupiter{CatalogMintPage: store.CatalogMintPage, Client: client, DEXClient: dexClient, APIKey: os.Getenv("JUPITER_API_KEY")}
	wake := make(chan struct{}, 1)
	var workers sync.WaitGroup
	signer, err := execution.SwapClientFromEnv()
	if err != nil {
		return err
	}
	if os.Getenv("MOONARCH_PHANTOM_MAINNET_ENABLED") == "true" || signer != nil {
		venue, err := execution.NewPhantomMarket(os.Getenv("JUPITER_API_KEY"), os.Getenv("MOONARCH_SOLANA_RPC_URL"))
		if err != nil {
			return err
		}
		if signer != nil {
			workers.Go(func() { store.RunAutonomousSwaps(ctx, signer, jupiter, venue) })
		}
		workers.Go(func() {
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					next, done := context.WithTimeout(ctx, 10*time.Second)
					err := store.SettleNextPhantom(next, venue)
					done()
					if err != nil && ctx.Err() == nil {
						slog.Warn("Phantom settlement pending", "error", err)
					}
				}
			}
		})
	}
	if keeper != nil {
		workers.Go(func() { store.RunVaultReceipts(ctx, keeper) })
		for range 2 {
			workers.Go(func() { store.RunVault(ctx, keeper, jupiter) })
		}
	}
	if key != "" {
		ai := workspace.NewAIIntegration(store, key)
		workers.Go(func() { ai.Run(ctx) })
	}
	// Keep quota claims independent from connections held by screen workers.
	quotaDB, err := sql.Open("pgx", url)
	if err != nil {
		return err
	}
	defer quotaDB.Close()
	quotaDB.SetMaxOpenConns(2)
	paperJupiter := jupiter
	paperJupiter.Client = &http.Client{Timeout: client.Timeout, CheckRedirect: client.CheckRedirect, Transport: market.JupiterTransport{DB: quotaDB}}

	var engines []workspace.Simulator
	for _, mode := range []string{"PAPER", "SHADOW"} {
		session, err := store.Session(ctx, mode)
		if err != nil {
			return err
		}
		engine := workspace.Simulator{Store: store, SessionID: session.ID}
		if err := engine.AuditPaper(ctx, true); err != nil {
			return err
		}
		engines = append(engines, engine)
	}
	agents, err := store.AgentSimulators(ctx)
	if err != nil {
		return err
	}
	blitz, err := store.Session(ctx, "PAPER_BLITZ_24H")
	if err != nil {
		return err
	}
	agents = append(agents, workspace.Simulator{Store: store, SessionID: blitz.ID})
	retired, err := store.RetiredAgentExits(ctx)
	if err != nil {
		return err
	}
	for _, agent := range append(agents, retired...) {
		if err := agent.AuditPaper(ctx, true); err != nil {
			return err
		}
		workers.Go(func() { agent.RunExits(ctx, paperJupiter) })
		workers.Go(func() { agent.Watch(ctx) })
	}
	workers.Go(func() { workspace.RunAgentEntries(ctx, agents, paperJupiter) })
	for _, engine := range engines {
		workers.Go(func() { engine.RunExits(ctx, paperJupiter) })
		workers.Go(func() { engine.Watch(ctx) })
		workers.Go(func() { engine.RunEntries(ctx, paperJupiter) })
	}
	shieldRPC, err := market.NewSolana(client, os.Getenv("MOONARCH_SOLANA_RPC_URL"))
	if err != nil {
		return err
	}
	workers.Go(func() {
		store.Screen(ctx, market.Screener{Solana: shieldRPC, Jupiter: paperJupiter, HeliusKey: os.Getenv("HELIUS_API_KEY"), KnownHolders: store.KnownHolderAccounts}, screenInterval, queueWorkers)
	})
	workers.Go(func() { solana.Listen(ctx, wake) })
	for _, source := range []market.Source{
		{Name: "dex", Interval: 5 * time.Second, Read: reader.SnapshotBatch},
		{Name: "discovery", Interval: 15 * time.Second, Read: paperJupiter.Discover},
		{Name: "solana", Interval: 12 * time.Second, Wake: wake, Read: solana.Read},
		{Name: "jupiter", Interval: 30 * time.Second, Read: paperJupiter.Read},
	} {
		workers.Go(func() { store.Poll(ctx, source) })
	}
	done := make(chan error, 1)
	go func() { done <- server.Listen(addr) }()
	slog.Info("foundation API starting", "listen", addr)
	select {
	case err = <-done:
		stop()
	case <-ctx.Done():
		err = server.ShutdownWithTimeout(5 * time.Second)
	}
	workers.Wait()
	return err
}
