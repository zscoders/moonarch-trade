package workspace

import (
	"testing"
	"time"
)

func TestGoogleAccountRegistrationAndOwnership(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{DB: db}
	const owner = "operator@gmail.com"
	if _, err := db.ExecContext(ctx, "INSERT INTO local_google_operator(pending_email) VALUES ($1)", owner); err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(time.Hour)
	signIn := func(token, subject, email string, expiry time.Time, authoritative bool) {
		t.Helper()
		if err := s.CreateOperatorSession(ctx, token, subject, email, expiry, authoritative); err != nil {
			t.Fatal(err)
		}
	}
	check := func(token, subject, email string, operator bool) {
		t.Helper()
		a, err := s.OperatorSession(ctx, token)
		if err != nil || a.Subject != subject || a.Email != email || a.Operator != operator {
			t.Fatalf("unexpected account %+v %v", a, err)
		}
	}
	signIn("member", "google-b", "member@example.com", expires, true)
	signIn("untrusted", "google-c", owner, expires, false)
	signIn("owner", "google-a", owner, expires, true)
	signIn("return", "google-a", "renamed@gmail.com", expires, true)
	check("member", "google-b", "member@example.com", false)
	check("untrusted", "google-c", owner, false)
	check("owner", "google-a", "renamed@gmail.com", true)
	check("return", "google-a", "renamed@gmail.com", true)
	check("invalid", "", "", false)
	if err := s.RevokeOperatorSession(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	check("owner", "", "", false)
	check("member", "google-b", "member@example.com", false)
	signIn("expired", "google-b", "member@example.com", time.Now().Add(-time.Hour), true)
	check("expired", "", "", false)
	var n int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM google_accounts").Scan(&n); err != nil || n != 3 {
		t.Fatal("account registration", n, err)
	}
}
