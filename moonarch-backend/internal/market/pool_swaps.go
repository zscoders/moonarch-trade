// Read-only confirmed swap events for the two DEX programs supported by the screener.
package market

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	solkey "github.com/gagliardetto/solana-go"
	"github.com/gorilla/websocket"
	"moonarch-backend/internal/shield"
)

type PoolSwap struct {
	ID    string  `json:"id"`
	At    int64   `json:"at"` // Unix seconds; Whirlpool logs use confirmation receipt time.
	Slot  uint64  `json:"slot"`
	Price float64 `json:"price"` // quote units per displayed token
}

type swapDecoder struct {
	pool       solkey.PublicKey
	program    string
	nativeBase bool
	scale      float64
}

func mintDecimals(a *shield.Account) (int, bool) {
	if a == nil || (a.Owner != shield.SPL && a.Owner != shield.Token2022) {
		return 0, false
	}
	var data struct {
		Parsed struct {
			Type string
			Info struct{ Decimals *uint8 }
		}
	}
	if json.Unmarshal(a.Data, &data) != nil || data.Parsed.Type != "mint" || data.Parsed.Info.Decimals == nil {
		return 0, false
	}
	return int(*data.Parsed.Info.Decimals), true
}

func (s *Solana) swapDecoder(ctx context.Context, pair shield.Pair) (swapDecoder, error) {
	var d swapDecoder
	base, quote := pair.BaseToken.Address, pair.QuoteToken.Address
	var err error
	if d.pool, err = solkey.PublicKeyFromBase58(pair.PairAddress); err != nil {
		return d, Issue("INVALID_POOL")
	}
	ep := s.endpoints[0]
	if err = s.verify(ctx, ep); err != nil {
		return d, err
	}
	accounts, err := s.accounts(ctx, ep, []string{pair.PairAddress, base, quote}, 0)
	if err != nil {
		return d, err
	}
	pool := accounts.Values[pair.PairAddress]
	if pool == nil {
		return d, Issue("POOL_UNAVAILABLE")
	}
	if _, ok := screenPool(pool, pair); !ok {
		return d, Issue("UNSUPPORTED_POOL")
	}
	baseDec, okB := mintDecimals(accounts.Values[base])
	quoteDec, okQ := mintDecimals(accounts.Values[quote])
	if !okB || !okQ {
		return d, Issue("INVALID_RESPONSE")
	}
	d.scale = math.Pow10(baseDec - quoteDec)
	d.program = pool.Owner
	if d.program == shield.PumpSwap {
		native, _ := shield.DecodePool(pool)
		d.nativeBase = native.Base == base
	} else {
		// Whirlpool stores A/B in ascending mint byte order.
		a, _ := solkey.PublicKeyFromBase58(base)
		b, _ := solkey.PublicKeyFromBase58(quote)
		d.nativeBase = bytes.Compare(a[:], b[:]) < 0
	}
	return d, nil
}

var buyEvent = sha256.Sum256([]byte("event:BuyEvent"))
var sellEvent = sha256.Sum256([]byte("event:SellEvent"))
var tradedEvent = sha256.Sum256([]byte("event:Traded"))

func (d swapDecoder) event(encoded string, now int64) (PoolSwap, bool) {
	b, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(b) < 8 {
		return PoolSwap{}, false
	}
	var a, q uint64
	at := now
	switch d.program {
	case shield.PumpSwap:
		// Pump AMM BuyEvent/SellEvent share this prefix: timestamp, base
		// amount, six fields through quote amount, fees, then the pool key.
		if len(b) < 152 || !(bytes.Equal(b[:8], buyEvent[:8]) || bytes.Equal(b[:8], sellEvent[:8])) || !bytes.Equal(b[120:152], d.pool[:]) {
			return PoolSwap{}, false
		}
		at = int64(binary.LittleEndian.Uint64(b[8:16]))
		a, q = binary.LittleEndian.Uint64(b[16:24]), binary.LittleEndian.Uint64(b[64:72])
	case shield.WhirlpoolProgram:
		if len(b) < 121 || !bytes.Equal(b[:8], tradedEvent[:8]) || !bytes.Equal(b[8:40], d.pool[:]) || b[40] > 1 {
			return PoolSwap{}, false
		}
		a, q = binary.LittleEndian.Uint64(b[73:81]), binary.LittleEndian.Uint64(b[81:89])
		if b[40] == 0 {
			a, q = q, a
		}
	default:
		return PoolSwap{}, false
	}
	if !d.nativeBase {
		a, q = q, a
	}
	if a == 0 || q == 0 || at <= 0 {
		return PoolSwap{}, false
	}
	price := float64(q) / float64(a) * d.scale
	return PoolSwap{At: at, Price: price}, price > 0 && !math.IsInf(price, 0)
}

// A transaction can route through multiple pools or catch a failed CPI. Only
// retain events emitted by the selected program whose invocation succeeded.
func (d swapDecoder) trades(logs []string, signature string, slot uint64, now int64) []PoolSwap {
	type frame struct {
		program string
		start   int
	}
	var stack []frame
	var swaps []PoolSwap
	for i, line := range logs {
		if data, ok := strings.CutPrefix(line, "Program data: "); ok {
			if len(stack) > 0 && stack[len(stack)-1].program == d.program {
				if tick, ok := d.event(data, now); ok {
					tick.ID = signature + "." + strconv.Itoa(i)
					tick.Slot = slot
					swaps = append(swaps, tick)
				}
			}
			continue
		}
		if !strings.HasPrefix(line, "Program ") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		switch f[2] {
		case "invoke":
			stack = append(stack, frame{f[1], len(swaps)})
		case "failed:", "success":
			if len(stack) == 0 || stack[len(stack)-1].program != f[1] {
				return nil
			}
			if f[2] == "failed:" {
				swaps = swaps[:stack[len(stack)-1].start]
			}
			stack = stack[:len(stack)-1]
		}
	}
	if len(stack) > 0 {
		return swaps[:stack[0].start]
	}
	return swaps
}

// StreamPoolSwaps opens one upstream subscription for the selected chart. The
// caller owns reconnect and history reconciliation. Cancellation closes the socket.
func (s *Solana) StreamPoolSwaps(ctx context.Context, pair shield.Pair, ready func(), emit func(PoolSwap)) error {
	d, err := s.swapDecoder(ctx, pair)
	if err != nil {
		return err
	}
	dial, cancel := context.WithTimeout(ctx, 7*time.Second)
	streamURL := s.wsURL
	if s.endpoints[0] == publicRPC {
		// PublicNode may acknowledge confirmed logs subscriptions without
		// delivering notifications. Use the cluster's public mainnet socket.
		streamURL = "wss://api.mainnet.solana.com"
	}
	conn, resp, err := websocket.DefaultDialer.DialContext(dial, streamURL, nil)
	cancel()
	if err != nil {
		if resp != nil {
			resp.Body.Close()
			if issue := statusError(resp.StatusCode); issue != nil {
				return issue
			}
		}
		return Issue("UNAVAILABLE")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn.SetReadLimit(512 << 10)
	if err = conn.SetWriteDeadline(time.Now().Add(4 * time.Second)); err != nil {
		return err
	}
	if err = conn.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "logsSubscribe", "params": []any{map[string]any{"mentions": []string{pair.PairAddress}}, map[string]string{"commitment": "confirmed"}}}); err != nil {
		return err
	}
	var ack struct {
		ID     int
		Result *uint64
	}
	conn.SetReadDeadline(time.Now().Add(8 * time.Second))
	if conn.ReadJSON(&ack) != nil || ack.ID != 1 || ack.Result == nil {
		return Issue("SUBSCRIPTION_FAILED")
	}
	ready()
	// Pong deadlines also detect dead connections on pools with no activity.
	conn.SetReadDeadline(time.Now().Add(50 * time.Second))
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(50 * time.Second)) })
	done := make(chan struct{})
	defer close(done)
	go func() {
		tick := time.NewTicker(20 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				if conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(4*time.Second)) != nil {
					conn.Close()
					return
				}
			}
		}
	}()
	for {
		var msg struct {
			Method string
			Params struct {
				Subscription uint64
				Result       struct {
					Context struct{ Slot uint64 }
					Value   struct {
						Signature string
						Logs      []string
						Err       json.RawMessage
					}
				}
			}
		}
		if err = conn.ReadJSON(&msg); err != nil {
			return err
		}
		r := msg.Params.Result
		if msg.Method != "logsNotification" || msg.Params.Subscription != *ack.Result || r.Context.Slot == 0 || r.Value.Signature == "" || string(r.Value.Err) != "null" {
			continue
		}
		for _, swap := range d.trades(r.Value.Logs, r.Value.Signature, r.Context.Slot, time.Now().Unix()) {
			emit(swap)
		}
	}
}

// DEX Screener reports both USD/base and quote/base. Their ratio is USD/quote.
// This independent reference never creates a swap or a candle on its own.
func (s *Solana) PoolQuoteUSD(ctx context.Context, pair shield.Pair) (float64, time.Time, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.dexscreener.com/latest/dex/pairs/solana/"+pair.PairAddress, nil)
	if err != nil {
		return 0, time.Time{}, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, time.Time{}, err
	}
	defer resp.Body.Close()
	if err = statusError(resp.StatusCode); err != nil {
		return 0, time.Time{}, err
	}
	at, err := observedTime(resp.Header, time.Now().UTC())
	if err != nil {
		return 0, at, err
	}
	var out struct {
		Pairs []struct {
			ChainID, PairAddress, PriceNative, PriceUSD string
			BaseToken, QuoteToken                       shield.Token
		}
	}
	if err = readJSON(resp.Body, &out); err != nil {
		return 0, at, err
	}
	for _, p := range out.Pairs {
		if p.ChainID != "solana" || p.PairAddress != pair.PairAddress || p.BaseToken.Address != pair.BaseToken.Address || p.QuoteToken.Address != pair.QuoteToken.Address {
			continue
		}
		usd, e1 := strconv.ParseFloat(p.PriceUSD, 64)
		native, e2 := strconv.ParseFloat(p.PriceNative, 64)
		rate := usd / native
		if e1 == nil && e2 == nil && usd > 0 && native > 0 && rate > 0 && !math.IsInf(rate, 0) && !math.IsNaN(rate) {
			return rate, at, nil
		}
	}
	return 0, at, Issue("PRICE_UNAVAILABLE")
}
