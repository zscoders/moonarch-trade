// A dedicated local signer process. No private key is mounted into the API.
package main

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"moonarch-backend/internal/execution"
)

func run() error {
	approval := flag.String("approval", "", "reviewed one-use local approval JSON")
	keyPath := flag.String("key", "", "dedicated local Solana keypair JSON, mode 0600")
	transitURL := flag.String("transit", "", "loopback OpenBao address")
	transitName := flag.String("transit-key", "", "approved Ed25519 Transit key name")
	transitVersion := flag.Int("transit-version", 0, "approved Transit key version")
	tokenFile := flag.String("transit-token-file", "", "private file containing a sign-only token")
	jup := flag.String("jupiter", "", "loopback Jupiter-compatible base URL")
	rpc := flag.String("rpc", "", "loopback Solana RPC base URL")
	resume := flag.String("resume", "", "resume an existing local intent by UUID")
	flag.Parse()
	usingTransit := *transitURL != "" || *transitName != "" || *transitVersion != 0 || *tokenFile != ""
	if usingTransit && (*keyPath != "" || *resume != "") {
		return errors.New("specify Transit only for a new approval and without a file key")
	}
	var a execution.Approval
	if (*approval == "") == (*resume == "") {
		return errors.New("specify one of -approval or -resume")
	}
	if *approval != "" {
		b, err := os.ReadFile(*approval)
		if err != nil {
			return errors.New("local approval file required")
		}
		if err = json.Unmarshal(b, &a); err != nil {
			return errors.New("invalid local approval")
		}
	}
	var key ed25519.PrivateKey
	if *keyPath != "" {
		f, err := os.Open(*keyPath)
		if err != nil {
			return errors.New("cannot open dedicated key")
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return errors.New("dedicated key must be a private regular file")
		}
		if err = json.NewDecoder(f).Decode(&key); err != nil || len(key) != ed25519.PrivateKeySize {
			return errors.New("invalid keypair")
		}
		key = ed25519.NewKeyFromSeed(key.Seed())
	}
	if os.Getenv("DATABASE_URL") == "" {
		return errors.New("DATABASE_URL required")
	}
	db, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))
	if err != nil {
		return errors.New("invalid database configuration")
	}
	defer db.Close()
	r, err := execution.NewLocal(db, *jup, *rpc)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if *resume != "" {
		a, err = r.Approval(ctx, *resume)
		if err != nil {
			return err
		}
	}
	var state string
	if usingTransit {
		signer, signerErr := execution.NewTransitSigner(*transitURL, *transitName, *tokenFile, *transitVersion, a.Payer)
		if signerErr != nil {
			return signerErr
		}
		state, err = r.RunWithSigner(ctx, a, signer)
	} else {
		state, err = r.Run(ctx, a, key)
	}
	for err == nil && state == "UNKNOWN" {
		select {
		case <-ctx.Done():
			fmt.Println("UNKNOWN")
			return errors.New("finalization pending; resume this intent by ID")
		case <-time.After(2 * time.Second):
		}
		state, err = r.Run(ctx, a, nil)
	}
	if state != "" {
		fmt.Println(state)
		if state == "FAILED" || state == "MISMATCH" {
			return errors.New("local execution requires review")
		}
	}
	return err
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
