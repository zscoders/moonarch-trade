package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"moonarch-backend/internal/shield"
)

func TestFrozenResearchReplay(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{db}
	last := SeedPaperCandidate(t, s, ctx)
	var first bytes.Buffer
	if err := s.ExportResearch(ctx, &first, last, 0, false); err != nil {
		t.Fatal(err)
	}
	var newest struct {
		ID                      int64
		Verified, EntryGate, S1 bool
		Quantity                string
		Features                map[string]float64
	}
	raw := bytes.Split(bytes.TrimSpace(first.Bytes()), []byte("\n"))
	if err := json.Unmarshal(raw[len(raw)-1], &newest); err != nil {
		t.Fatal(err)
	}
	if newest.ID != last || !newest.Verified || newest.S1 || newest.EntryGate {
		t.Fatalf("baseline replay mismatch: %+v", newest)
	}
	// The legacy paired reverse can quote a different quantity from the buy
	// minimum. Such a row must WAIT despite a qualifying strategy score.
	if newest.Quantity != "9990" {
		t.Fatal("bad input quantity", newest)
	}
	_, err := db.ExecContext(ctx, "INSERT INTO research_exit_quotes(screen_id,tick,quantity,issue) VALUES ($1,1,9990,'NO_ROUTE')", last)
	if err != nil {
		t.Fatal(err)
	}
	var again bytes.Buffer
	if err = s.ExportResearch(ctx, &again, last, 0, false); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.Bytes(), again.Bytes()) {
		t.Fatal("research watermark changed")
	}
	if err = s.ExportResearch(ctx, &again, last+1, 0, false); !errors.Is(err, ErrCursor) {
		t.Fatal(err)
	}

	// The next screen uses the same frozen AR-S1 score and a new pair with
	// matching executable units. It must be available to both strategies.
	var c shield.Candidate
	var evidence shield.Evidence
	var rawEvidence, rawDiscovery []byte
	err = db.QueryRowContext(ctx, `SELECT p.evidence,m.sequence,m.observed_at,m.payload
 FROM token_security_snapshots p JOIN market_events m ON p.discovery=m.sequence WHERE p.id=$1`, last).
		Scan(&rawEvidence, &c.Sequence, &c.ObservedAt, &rawDiscovery)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(rawEvidence, &evidence); err != nil {
		t.Fatal(err)
	}
	decodeDiscovery(&c, rawDiscovery)
	evidence.ReverseAtMinimum = true
	evidence.Pair.PriceChange["h24"] = 120
	type counts = struct{ Buys, Sells *int64 }
	shortBuys, shortSells, hourBuys, hourSells := int64(9), int64(1), int64(40), int64(10)
	evidence.Pair.Txns = map[string]counts{"m5": {&shortBuys, &shortSells}, "h1": {&hourBuys, &hourSells}}
	evidence.Quotes[1].Order.InAmount = evidence.Quotes[0].Order.OtherAmountThreshold
	if err = s.saveScreen(ctx, c, evidence, last); err != nil {
		t.Fatal(err)
	}
	again.Reset()
	if err = s.ExportResearch(ctx, &again, -1, -1, false); err != nil {
		t.Fatal(err)
	}
	raw = bytes.Split(bytes.TrimSpace(again.Bytes()), []byte("\n"))
	if err = json.Unmarshal(raw[len(raw)-1], &newest); err != nil {
		t.Fatal(err)
	}
	if !newest.S1 || !newest.EntryGate || !newest.Verified || newest.Quantity != "9990" {
		t.Fatalf("qualified conservative fill did not replay: %+v", newest)
	}
	if newest.Features["momentum_h24"] != 120 || newest.Features["txnShare5mOf1h"] != .2 {
		t.Fatalf("missing momentum context: %+v", newest.Features)
	}
}

func TestFirstSuccessorReplayAndExitScheduling(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{DB: db}
	base := SeedPaperCandidate(t, s, ctx)
	var discovery int64
	if err := db.QueryRowContext(ctx, "SELECT discovery FROM token_security_snapshots WHERE id=$1", base).Scan(&discovery); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM research_exit_inputs WHERE screen_id=$1 AND quantity='9990'", base).Scan(&n); err != nil || n != 1 {
		t.Fatalf("entry minimum missing: %d, %v", n, err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO research_rescreen_requests VALUES($1,$2)", discovery, base); err != nil {
		t.Fatal(err)
	}
	read := captureFunc(func(c shield.Candidate) shield.Evidence { return shield.Evidence{DecisionAt: time.Now().UTC()} })
	if worked, err := s.screenOne(ctx, read); err != nil || !worked {
		t.Fatal(worked, err)
	}
	if worked, err := s.screenOne(ctx, read); err != nil || worked {
		t.Fatalf("replayed request created a second snapshot: %v %v", worked, err)
	}
	var successor int64
	if err := db.QueryRowContext(ctx, "SELECT max(id) FROM token_security_snapshots").Scan(&successor); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM research_exit_inputs WHERE screen_id=$1", successor).Scan(&n); err != nil || n != 0 {
		t.Fatalf("missing buy scheduled an exit: %d %v", n, err)
	}
	_ = SeedPaperCandidate(t, s, ctx)
	var cap int64
	if err := db.QueryRowContext(ctx, "SELECT max(id) FROM token_security_snapshots").Scan(&cap); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := s.ExportResearchCohort(ctx, &buf, cap, 0, ResearchCohort{From: base, Through: base, After: base, Rule: shield.LegacyVersion}); err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n"))
	if len(lines) != 2 {
		t.Fatalf("expected one successor, got %d lines", len(lines))
	}
	var record struct {
		ID                                   int64
		Verified                             bool
		EvaluationRule, ArchivedRule, Shield string
	}
	if err := json.Unmarshal(lines[1], &record); err != nil {
		t.Fatal(err)
	}
	if record.ID != successor || !record.Verified || record.EvaluationRule != shield.LegacyVersion || record.ArchivedRule != shield.Version || record.Shield != "BLOCK" {
		t.Fatalf("incorrect replay %+v", record)
	}
}
