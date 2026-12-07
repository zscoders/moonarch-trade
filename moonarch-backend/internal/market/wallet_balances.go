package market

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"moonarch-backend/internal/shield"
)

type WalletHolding struct {
	Mint     string   `json:"mint"`
	Symbol   string   `json:"symbol"`
	Raw      string   `json:"balanceRaw"`
	Decimals *int     `json:"decimals"`
	USD      *float64 `json:"usdValue"`
}

type WalletBalancePage struct {
	Address   string          `json:"address"`
	Page      int             `json:"page"`
	HasMore   bool            `json:"hasMore"`
	Holdings  []WalletHolding `json:"holdings"`
	PricedUSD *float64        `json:"pricedUsd"`
	ReadAt    time.Time       `json:"readAt"`
}

var walletHTTP = &http.Client{
	Timeout:       4 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func ReadWalletBalances(ctx context.Context, address, key string, page int) (WalletBalancePage, error) {
	return walletBalances(ctx, walletHTTP, address, key, page)
}

func walletBalances(ctx context.Context, client *http.Client, address, key string, page int) (WalletBalancePage, error) {
	var result WalletBalancePage
	if key == "" || !shield.ValidKey(address) || page < 1 {
		return result, Issue("INVALID_CONFIG")
	}
	endpoint := "https://api.helius.xyz/v1/wallet/" + address + "/balances?showNative=true&showNfts=false&showZeroBalance=false&limit=100&page=" + strconv.Itoa(page)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return result, Issue("INVALID_CONFIG")
	}
	req.Header.Set("X-Api-Key", key)
	var response struct {
		Balances   []WalletHolding
		Pagination struct {
			Page    int
			HasMore *bool
		}
	}
	if err := fetch(client, req, &response); err != nil {
		return result, err
	}
	if response.Balances == nil || len(response.Balances) > 100 || response.Pagination.Page != page || response.Pagination.HasMore == nil {
		return result, Issue("INVALID_RESPONSE")
	}
	total, hasPrice, unpriced := 0.0, false, false
	for _, holding := range response.Balances {
		if !shield.ValidKey(holding.Mint) || holding.Decimals == nil || *holding.Decimals < 0 || *holding.Decimals > 255 ||
			holding.Raw == "" || len(holding.Raw) > 40 || strings.Trim(holding.Raw, "0123456789") != "" {
			return result, Issue("INVALID_RESPONSE")
		}
		if strings.TrimLeft(holding.Raw, "0") == "" {
			continue
		}
		if holding.USD == nil {
			unpriced = true
			continue
		}
		if *holding.USD < 0 {
			return result, Issue("INVALID_RESPONSE")
		}
		total += *holding.USD
		hasPrice = true
	}
	result = WalletBalancePage{Address: address, Page: page, HasMore: *response.Pagination.HasMore, Holdings: response.Balances, ReadAt: time.Now().UTC()}
	if hasPrice || !unpriced {
		result.PricedUSD = &total
	}
	return result, nil
}
