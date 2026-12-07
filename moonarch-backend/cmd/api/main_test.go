package main

import "testing"

func TestLiveStartupRefused(t *testing.T) {
	t.Setenv("MOONARCH_LIVE_ENABLED", "true")
	t.Setenv("DATABASE_URL", "")
	if err := run(); err == nil || err.Error() != "this build requires live execution disabled" {
		t.Fatalf("live must be refused before any database or network startup, got %v", err)
	}
}
