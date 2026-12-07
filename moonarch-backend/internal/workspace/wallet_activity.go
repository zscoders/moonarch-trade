package workspace

import (
	"context"
	"encoding/json"
	"sort"

	"moonarch-backend/internal/paper"
	"moonarch-backend/internal/shield"
)

type WalletActivityRow struct {
	Wallet    string `json:"wallet"`
	Pool      string `json:"pool"`
	Symbol    string `json:"symbol"`
	Screen    int64  `json:"screen,string"`
	Slot      uint64 `json:"slot,string"`
	Buy       bool   `json:"buy"`
	Swaps     int    `json:"swaps"`
	Cycles    int    `json:"cycles"`
	Wins      int    `json:"wins"`
	Qualified bool   `json:"qualified"`
}

type WalletActivity struct {
	Through int64               `json:"through,string"`
	Screens int                 `json:"screens"`
	Wallets int                 `json:"wallets"`
	Rows    []WalletActivityRow `json:"rows"`
}

// Read a bounded slice of the public archive with the swap decoder used by AR-S1.
func (s Store) WalletActivity(ctx context.Context) (WalletActivity, error) {
	result := WalletActivity{Rows: []WalletActivityRow{}}
	rows, err := s.DB.QueryContext(ctx, `SELECT id,report->>'pool',mint,evidence#>>'{pair,quoteToken,address}',
	coalesce(report->>'symbol',''),evidence->'trace' FROM
	(SELECT id,report,mint,evidence FROM token_security_snapshots ORDER BY id DESC LIMIT 256) recent ORDER BY id`)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	type group struct{ pool, wallet string }
	history := map[group][]shield.WalletSwap{}
	last := map[group]WalletActivityRow{}
	seen := map[[2]string]bool{}
	wallets := map[string]bool{}
	for rows.Next() {
		var id int64
		var pool, mint, quote *string
		var symbol string
		var raw []byte
		if err := rows.Scan(&id, &pool, &mint, &quote, &symbol, &raw); err != nil {
			return result, err
		}
		result.Through, result.Screens = id, result.Screens+1
		if len(raw) == 0 || pool == nil || mint == nil || quote == nil {
			continue
		}
		var trace shield.Trace
		if err := json.Unmarshal(raw, &trace); err != nil {
			return result, err
		}
		swap, ok := shield.SampleSwap(&trace, *pool, *mint, *quote)
		if !ok {
			continue
		}
		event := [2]string{*pool, swap.Signature}
		if seen[event] {
			continue
		}
		seen[event] = true
		key := group{*pool, swap.Wallet}
		previous := history[key]
		cycles, wins := paper.BuyerHistory(swap, previous)
		history[key] = append(previous, swap)
		wallets[swap.Wallet] = true
		last[key] = WalletActivityRow{Wallet: swap.Wallet, Pool: *pool, Symbol: symbol, Screen: id, Slot: swap.Slot, Buy: swap.Buy,
			Swaps: len(history[key]), Cycles: cycles, Wins: wins, Qualified: swap.Buy && paper.QualifyingCycles(cycles, wins)}
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	for _, row := range last {
		result.Rows = append(result.Rows, row)
	}
	sort.Slice(result.Rows, func(i, j int) bool {
		a, b := result.Rows[i], result.Rows[j]
		if a.Qualified != b.Qualified {
			return a.Qualified
		}
		return a.Screen > b.Screen
	})
	result.Wallets = len(wallets)
	return result, nil
}
