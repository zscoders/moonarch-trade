package workspace

import "testing"

func TestWalletActivityTracksDistinctPriorCycles(t *testing.T) {
	ctx, open := testSchema(t)
	db := open()
	defer db.Close()
	s := Store{DB: db}
	screen := SeedPaperCandidate(t, s, ctx)
	activity, err := s.WalletActivity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if activity.Through != screen || activity.Wallets != 1 || len(activity.Rows) != 1 {
		t.Fatalf("unexpected sample %#v", activity)
	}
	row := activity.Rows[0]
	if !row.Qualified || row.Cycles != 3 || row.Wins != 3 || row.Swaps != 7 {
		t.Fatalf("incorrect wallet history %#v", row)
	}
}
