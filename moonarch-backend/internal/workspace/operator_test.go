package workspace

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestOperatorSessionPersistence(t *testing.T) {
	_, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{DB: db}
	ctx := context.Background()
	const token, email = "test-session", "operator@gmail.com"
	if err := s.CreateOperatorSession(ctx, token, "google-subject", email, time.Now().Add(time.Hour), false); err != nil {
		t.Fatal(err)
	}
	check := func(token, email string, want bool) {
		t.Helper()
		valid, err := s.OperatorSession(ctx, token, email)
		if err != nil || (valid != "") != want {
			t.Fatalf("session valid=%v err=%v", valid, err)
		}
	}
	check(token, email, true)
	check(token, "other@gmail.com", false)
	check("invalid", email, false)
	if err := s.RevokeOperatorSession(ctx, token); err != nil {
		t.Fatal(err)
	}
	check(token, email, false)
	if err := s.CreateOperatorSession(ctx, token, "google-subject", email, time.Now().Add(-time.Hour), false); err != nil {
		t.Fatal(err)
	}
	check(token, email, false)
}

func TestLocalGoogleOperatorEnrollment(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{DB: db}
	expires := time.Now().Add(time.Hour)
	if err := s.CreateOperatorSession(ctx, "first", "subject-a", "first@gmail.com", expires, true); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeOperatorSession(ctx, "first"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateOperatorSession(ctx, "other", "subject-b", "first@gmail.com", expires, true); !errors.Is(err, ErrLocalOperatorMismatch) {
		t.Fatalf("unexpected result for second subject: %v", err)
	}
	if err := s.CreateOperatorSession(ctx, "return", "subject-a", "changed@gmail.com", expires, true); err != nil {
		t.Fatal(err)
	}
	got, err := s.OperatorSession(ctx, "return", "")
	if err != nil || got != "changed@gmail.com" {
		t.Fatalf("returning operator: %q %v", got, err)
	}
}
