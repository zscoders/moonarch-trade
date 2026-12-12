package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"moonarch-backend/internal/execution"
	"runtime/metrics"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v3"
	"moonarch-backend/internal/market"
	"moonarch-backend/internal/shield"
	"moonarch-backend/internal/workspace"
)

func New(store workspace.Store, key string, auth GoogleAuth) *fiber.App {
	return NewWithVault(store, key, auth, nil, false, nil)
}

func NewWithVault(store workspace.Store, key string, auth GoogleAuth, vault *execution.VaultMarket, keeperReady bool, swaps *market.Solana) *fiber.App {
	started := time.Now().UTC()
	app := fiber.New(fiber.Config{AppName: "moonarch.trade", ReadTimeout: 5 * time.Second, WriteTimeout: workspace.AIReviewTimeout + 5*time.Second, IdleTimeout: 30 * time.Second, BodyLimit: 4096})
	app.Use(func(c fiber.Ctx) error { c.Set("Cache-Control", "no-store"); return c.Next() })
	app.Get("/v1/auth/session", auth.session)
	app.Get("/v1/auth/google", auth.start)
	app.Get("/v1/auth/google/callback", auth.callback)
	app.Post("/v1/auth/logout", auth.logout)
	app.Use("/v1", auth.requireSession)
	app.Get("/v1/paper-agents/quotes", func(c fiber.Ctx) error {
		mint, pool := c.Query("mint"), c.Query("pool")
		if !shield.ValidKey(mint) || !shield.ValidKey(pool) {
			return c.SendStatus(400)
		}
		ctx, cancel := context.WithTimeout(c.Context(), 3*time.Second)
		defer cancel()
		quotes, err := store.AgentQuoteHistory(ctx, mint, pool)
		if err != nil {
			return unavailable(c)
		}
		return c.JSON(quotes)
	})
	app.Get("/v1/paper-agents/swaps", poolSwapSocket(store, auth, swaps))
	app.Get("/v1/paper-agents/socket", agentSocket(store, auth))
	app.Get("/v1/paper-agents", func(c fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.Context(), 4*time.Second)
		defer cancel()
		board, err := store.ReadAgentBoard(ctx, c.Query("scans") == "1")
		if err != nil {
			return unavailable(c)
		}
		return c.JSON(board)
	})
	app.Get("/v1/research", researchRead(store))
	app.Get("/v1/screener", func(c fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.Context(), 3*time.Second)
		defer cancel()
		activity, err := store.ScreeningActivity(ctx)
		if err != nil {
			return unavailable(c)
		}
		return c.JSON(activity)
	})
	app.Get("/v1/wallet-activity", func(c fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.Context(), 3*time.Second)
		defer cancel()
		activity, err := store.WalletActivity(ctx)
		if err != nil {
			return unavailable(c)
		}
		return c.JSON(activity)
	})
	app.Get("/healthz", func(c fiber.Ctx) error { return c.JSON(fiber.Map{"status": "ok"}) })
	app.Get("/readyz", func(c fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
		defer cancel()
		if err := store.DB.PingContext(ctx); err != nil {
			return unavailable(c)
		}
		return c.JSON(fiber.Map{"status": "ready"})
	})
	app.Get("/v1/engine/health", func(c fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
		defer cancel()
		feed, err := store.Feed(ctx)
		if err != nil {
			return unavailable(c)
		}
		state := "WAITING"
		if feed.LastAttempt != nil {
			state = "POLLING"
			if time.Since(*feed.LastAttempt) > market.MaxAge {
				state = "OVERDUE"
			}
		}
		samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/sched/goroutines:goroutines"}}
		metrics.Read(samples)
		return c.JSON(fiber.Map{"startedAt": started, "heapBytes": samples[0].Value.Uint64(), "goroutines": samples[1].Value.Uint64(), "dbWaitCount": store.DB.Stats().WaitCount, "marketWorker": state, "lastAttempt": feed.LastAttempt, "feedStatus": feed.Status, "signingAllowed": false})
	})
	app.Get("/v1/auto-trade/session", func(c fiber.Ctx) error {
		mode := c.Query("mode", "PAPER")
		switch mode {
		case "PAPER", "SHADOW":
		case "LIVE":
			return c.Status(403).JSON(fiber.Map{"code": "LIVE_DISABLED"})
		default:
			return c.Status(400).JSON(fiber.Map{"code": "UNSUPPORTED_MODE"})
		}
		ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
		defer cancel()
		session, err := store.Session(ctx, mode)
		if errors.Is(err, sql.ErrNoRows) {
			return c.Status(404).JSON(fiber.Map{"code": "SESSION_NOT_FOUND"})
		}
		if err != nil {
			return unavailable(c)
		}
		return c.JSON(session)
	})
	app.Get("/v1/market/sol-usdc", func(c fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
		defer cancel()
		feed, err := store.Feed(ctx)
		if err != nil {
			return unavailable(c)
		}
		return c.JSON(feed)
	})
	app.Get("/v1/ingestion/sources", func(c fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
		defer cancel()
		rows, err := store.Sources(ctx)
		if err != nil {
			return unavailable(c)
		}
		return c.JSON(rows)
	})
	app.Get("/v1/ingestion/replay", func(c fiber.Ctx) error {
		source := c.Query("source")
		switch source {
		case "", "solana", "dex", "discovery", "jupiter":
		default:
			return invalidReplay(c)
		}
		after, err := strconv.ParseInt(c.Query("after", "0"), 10, 64)
		if err != nil || after < 0 {
			return invalidReplay(c)
		}
		limit, err := strconv.Atoi(c.Query("limit", "25"))
		if err != nil || limit < 1 || limit > 100 {
			return invalidReplay(c)
		}
		var through *int64
		if val := c.Query("through"); val != "" {
			n, err := strconv.ParseInt(val, 10, 64)
			if err != nil || n < after {
				return invalidReplay(c)
			}
			through = &n
		}
		ctx, cancel := context.WithTimeout(c.Context(), 3*time.Second)
		defer cancel()
		page, err := store.Replay(ctx, source, after, through, limit)
		if errors.Is(err, workspace.ErrCursor) {
			return invalidReplay(c)
		}
		if err != nil {
			return unavailable(c)
		}
		return c.JSON(page)
	})
	app.Get("/v1/tokens", func(c fiber.Ctx) error {
		verdict := c.Query("verdict")
		after, e1 := strconv.ParseInt(c.Query("after", "0"), 10, 64)
		limit, e2 := strconv.Atoi(c.Query("limit", "10"))
		if e1 != nil || after < 0 || e2 != nil || limit < 1 || limit > 50 || (verdict != "" && verdict != "PASS" && verdict != "BLOCK" && verdict != "PENDING") {
			return invalidReplay(c)
		}
		var through *int64
		if v := c.Query("through"); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				return invalidReplay(c)
			}
			through = &n
		}
		ctx, cancel := context.WithTimeout(c.Context(), 3*time.Second)
		defer cancel()
		var discoveryThrough *int64
		if v := c.Query("discoveryThrough"); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				return invalidReplay(c)
			}
			discoveryThrough = &n
		}
		page, err := store.Tokens(ctx, after, through, discoveryThrough, limit, verdict)
		if errors.Is(err, workspace.ErrCursor) {
			return invalidReplay(c)
		}
		if err != nil {
			return unavailable(c)
		}
		return c.JSON(page)
	})
	app.Get("/v1/tokens/:mint", func(c fiber.Ctx) error {
		mint := c.Params("mint")
		id := int64(0)
		if !shield.ValidKey(mint) {
			return c.Status(400).JSON(fiber.Map{"code": "INVALID_MINT"})
		}
		if v := c.Query("snapshot"); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n <= 0 {
				return invalidReplay(c)
			}
			id = n
		}
		ctx, cancel := context.WithTimeout(c.Context(), 3*time.Second)
		defer cancel()
		d, err := store.Token(ctx, mint, id)
		if errors.Is(err, sql.ErrNoRows) {
			return c.Status(404).JSON(fiber.Map{"code": "SNAPSHOT_NOT_FOUND"})
		}
		if err != nil {
			return unavailable(c)
		}
		return c.JSON(d)
	})
	aiRoutes(app, workspace.NewAIIntegration(store, key), key)
	paperRoutes(app, store, key, auth)
	walletRoutes(app, store, key, auth.origin, vault, keeperReady)
	return app
}

func unavailable(c fiber.Ctx) error {
	return c.Status(503).JSON(fiber.Map{"code": "STORE_UNAVAILABLE", "retryable": true})
}

func invalidReplay(c fiber.Ctx) error {
	return c.Status(400).JSON(fiber.Map{"code": "INVALID_REPLAY_CURSOR"})
}
