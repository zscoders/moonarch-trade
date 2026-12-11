package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	ws "github.com/fasthttp/websocket"
	"github.com/gofiber/fiber/v3"

	"moonarch-backend/internal/market"
	"moonarch-backend/internal/shield"
	"moonarch-backend/internal/workspace"
)

type usdMark struct {
	price float64
	at    time.Time
}

func (m usdMark) current() bool {
	return m.price > 0 && !math.IsNaN(m.price) && !math.IsInf(m.price, 0) && time.Since(m.at) < market.MaxAge
}

func watchQuoteUSD(ctx context.Context, store workspace.Store, rpc *market.Solana, pair shield.Pair, marks chan<- usdMark) {
	refresh := time.NewTicker(20 * time.Second)
	defer refresh.Stop()
	for ctx.Err() == nil {
		var ref usdMark
		if pair.QuoteToken.Address == shield.WrappedSOL {
			feed, err := store.LatestFeed(ctx)
			if err == nil && feed.Status == "CURRENT" && feed.Snapshot != nil {
				ref.price, _ = strconv.ParseFloat(feed.Snapshot.PriceUSD, 64)
				ref.at = feed.Snapshot.ObservedAt
			}
		}
		if !ref.current() {
			ref.price, ref.at, _ = rpc.PoolQuoteUSD(ctx, pair)
		}
		select {
		case marks <- ref:
		case <-ctx.Done():
			return
		}
		select {
		case <-refresh.C:
		case <-ctx.Done():
			return
		}
	}
}

func poolSwapSocket(store workspace.Store, auth GoogleAuth, rpc *market.Solana) fiber.Handler {
	up := agentUpgrader(auth)
	return func(c fiber.Ctx) error {
		mint, pool := strings.Clone(c.Query("mint")), strings.Clone(c.Query("pool"))
		if !shield.ValidKey(mint) || !shield.ValidKey(pool) {
			return c.SendStatus(400)
		}
		ctx, cancel := context.WithTimeout(c.Context(), 3*time.Second)
		pair, err := store.AgentChartPair(ctx, mint, pool)
		cancel()
		if errors.Is(err, sql.ErrNoRows) {
			return c.SendStatus(404)
		}
		if err != nil || rpc == nil {
			return unavailable(c)
		}
		cookie := strings.Clone(c.Cookies(operatorCookie))
		return up.Upgrade(c.RequestCtx(), func(conn *ws.Conn) {
			defer conn.Close()
			send := func(v any) error {
				conn.SetWriteDeadline(time.Now().Add(4 * time.Second))
				return conn.WriteJSON(v)
			}
			status := func(state string) error { return send(fiber.Map{"type": "status", "state": state}) }
			if pair.DexID != "pumpswap" && pair.DexID != "orca" {
				status("unsupported")
				return
			}
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			conn.SetReadLimit(256)
			go func() {
				defer stop()
				for {
					if _, _, err := conn.ReadMessage(); err != nil {
						return
					}
				}
			}()
			// Wait for the listener to receive the acknowledgement before publishing
			// any swap. Closing the channel lets it drain swaps before reporting an error.
			ready := make(chan struct{})
			swaps := make(chan market.PoolSwap, 64)
			ended := make(chan error, 1)
			go func() {
				defer close(swaps)
				ended <- rpc.StreamPoolSwaps(ctx, pair, func() {
					select {
					case ready <- struct{}{}:
					case <-ctx.Done():
					}
				}, func(s market.PoolSwap) {
					select {
					case swaps <- s:
					case <-ctx.Done():
					}
				})
			}()
			marks := make(chan usdMark, 1)
			go watchQuoteUSD(ctx, store, rpc, pair, marks)
			beat := time.NewTicker(12 * time.Second)
			defer beat.Stop()
			var ref usdMark
			subscribed := false
			state := func() string {
				if !subscribed {
					return "connecting"
				}
				if !ref.current() {
					return "awaiting_usd"
				}
				return "subscribed"
			}
			sendSwap := func(s market.PoolSwap) error {
				s.Price *= ref.price
				if s.Price <= 0 || math.IsInf(s.Price, 0) || math.IsNaN(s.Price) {
					return nil
				}
				return send(fiber.Map{"type": "swap", "mint": mint, "pool": pool, "swap": s})
			}
			// While the initial USD lookup is in flight, retain a bounded tail.
			var pending []market.PoolSwap
			for {
				select {
				case <-ctx.Done():
					return
				case <-ready:
					subscribed = true
					if status(state()) != nil {
						return
					}
				case next := <-marks:
					if next.current() {
						ref = next
						for _, s := range pending {
							if time.Since(time.Unix(s.At, 0)) < market.MaxAge && sendSwap(s) != nil {
								return
							}
						}
						pending = nil
					}
					if status(state()) != nil {
						return
					}
				case <-beat.C:
					check, cancel := context.WithTimeout(ctx, 2*time.Second)
					account, err := auth.account(check, cookie)
					cancel()
					if err != nil || !account.Operator || status(state()) != nil {
						return
					}
				case swap, ok := <-swaps:
					if !ok {
						err := <-ended
						switch market.IssueCode(err) {
						case "UNSUPPORTED_POOL":
							status("unsupported")
						case "ACCESS_DENIED":
							status("rpc_denied")
						default:
							status("disconnected")
						}
						return
					}
					if !ref.current() {
						if len(pending) == 256 {
							pending = pending[1:]
						}
						pending = append(pending, swap)
						continue
					}
					if sendSwap(swap) != nil {
						return
					}
				}
			}
		})
	}
}
