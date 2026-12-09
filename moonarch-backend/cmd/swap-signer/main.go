// swap-signer runs in a separate container with exclusive access to the wallet key.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"moonarch-backend/internal/execution"
)

func run() error {
	venue, err := execution.NewPhantomMarket(os.Getenv("JUPITER_API_KEY"), os.Getenv("MOONARCH_SOLANA_RPC_URL"))
	if err != nil {
		return err
	}
	var handler http.Handler
	if os.Getenv("MOONARCH_SIGNER_MULTI") == "true" {
		registry, e := execution.OpenSwapRegistry(filepath.Join(os.Getenv("MOONARCH_SIGNER_STATE_DIR"), "wallets"), os.Getenv("MOONARCH_PUBLIC_ORIGIN"), venue)
		if e != nil {
			return e
		}
		defer registry.Close()
		handler = registry
	} else {
		raw, e := os.ReadFile(os.Getenv("MOONARCH_SIGNER_POLICY_FILE"))
		if e != nil {
			return errors.New("signer policy file unavailable")
		}
		var limits execution.SwapLimits
		if json.Unmarshal(raw, &limits) != nil {
			return errors.New("invalid signer policy")
		}
		signer, e := execution.OpenSwapSigner(os.Getenv("MOONARCH_SIGNER_KEY_FILE"), os.Getenv("MOONARCH_SIGNER_STATE_DIR"), limits, venue)
		if e != nil {
			return e
		}
		defer signer.Close()
		handler = signer
	}
	socket := os.Getenv("MOONARCH_SWAP_SIGNER_SOCKET")
	if !filepath.IsAbs(socket) {
		return errors.New("absolute Unix socket path required")
	}
	if err = os.MkdirAll(filepath.Dir(socket), 0700); err != nil {
		return err
	}
	// The journal lock above guarantees only one listener for this signer state.
	if info, e := os.Lstat(socket); e == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return errors.New("socket path contains a regular file")
		}
		if err = os.Remove(socket); err != nil {
			return err
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err = os.Chmod(socket, 0600); err != nil {
		return err
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 25 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 4096}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	slog.Info("isolated swap signer ready", "multiWallet", os.Getenv("MOONARCH_SIGNER_MULTI") == "true")
	select {
	case err = <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}
func check() error {
	client, err := execution.SwapClientFromEnv()
	if err != nil || client == nil {
		return errors.New("signer client configuration required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if client.Multi {
		if err := client.Health(ctx); err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]bool{"multiWallet": true})
	}
	limits, err := client.Limits(ctx)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(limits)
}

func main() {
	action := run
	if len(os.Args) == 2 && os.Args[1] == "check" {
		action = check
	}
	if err := action(); err != nil {
		slog.Error("swap signer stopped", "error", err)
		os.Exit(1)
	}
}
