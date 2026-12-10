package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"time"

	"moonarch-backend/internal/market"
	"moonarch-backend/internal/workspace"
)

// Local worker protocol. Reads a reconciled position and returns an AR decision
// against fresh SOL quotes. It has no signing or submission capability.
func solSignal() error {
	var request workspace.SOLSignalRequest
	dec := json.NewDecoder(io.LimitReader(os.Stdin, 8192))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&request); err != nil {
		return err
	}
	db, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	q := market.Jupiter{Client: &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}, APIKey: os.Getenv("JUPITER_API_KEY")}
	signal, err := (workspace.Store{DB: db}).SOLSignal(ctx, request, q)
	if err != nil && signal.Reason == "" {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(signal)
}
