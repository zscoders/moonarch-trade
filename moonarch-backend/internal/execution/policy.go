package execution

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	sol "github.com/gagliardetto/solana-go"
	"github.com/google/uuid"
)

var router = sol.MustPublicKeyFromBase58("JUP6LkbZbjS1jKKwapdHNy74zcZ3tLUZoi5QNyVTaV4")

type Approval struct {
	ID, PolicyVersion, Genesis                                                                      string
	Payer, InputMint, OutputMint, Pool, Authority, SourceVault, DestinationVault, PoolMint, PoolFee sol.PublicKey
	Input, Minimum, DailyInputCap, FeeCap, DailyFeeCap                                              int64
	Expires                                                                                         time.Time
}

func hashBytes(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func (a Approval) check() error {
	if _, err := uuid.Parse(a.ID); err != nil || a.PolicyVersion != Version || !a.Payer.IsOnCurve() || a.Input <= 0 || a.Minimum <= 0 || a.DailyInputCap < a.Input || a.FeeCap <= 0 || a.FeeCap > 100000 || a.DailyFeeCap < a.FeeCap || a.DailyFeeCap > 1_000_000 || a.InputMint == a.OutputMint {
		return ErrPolicy
	}
	if a.InputMint.String() == USDC {
		if a.Input > 1_000_000 || a.DailyInputCap > 8_000_000 {
			return ErrPolicy
		}
	} else if a.OutputMint.String() != USDC {
		return ErrPolicy
	}
	if !privateGenesis(a.Genesis) {
		return ErrPolicy
	}

	seen := map[sol.PublicKey]bool{}
	for _, key := range []sol.PublicKey{a.Payer, a.InputMint, a.OutputMint, a.Pool, a.Authority, a.SourceVault, a.DestinationVault, a.PoolMint, a.PoolFee, router, sol.TokenProgramID, sol.TokenSwapProgramID} {
		if key.IsZero() || seen[key] {
			return ErrPolicy
		}
		seen[key] = true
	}
	return nil
}
func (a Approval) accounts() ([]sol.PublicKey, error) {
	source, _, err := sol.FindAssociatedTokenAddress(a.Payer, a.InputMint)
	if err != nil {
		return nil, err
	}
	dest, _, err := sol.FindAssociatedTokenAddress(a.Payer, a.OutputMint)
	if err != nil {
		return nil, err
	}
	event, _, err := sol.FindProgramAddress([][]byte{[]byte("__event_authority")}, router)
	if err != nil {
		return nil, err
	}
	return []sol.PublicKey{sol.TokenProgramID, a.Payer, source, dest, router, a.OutputMint, router, event, router,
		sol.TokenSwapProgramID, sol.TokenProgramID, a.Pool, a.Authority, a.Payer, source, a.SourceVault, a.DestinationVault, dest, a.PoolMint, a.PoolFee}, nil
}
func (p localProvider) resolve(ctx context.Context, m *sol.Message) error {
	tables := map[sol.PublicKey]sol.PublicKeySlice{}
	for _, l := range m.AddressTableLookups {
		if _, ok := tables[l.AccountKey]; ok {
			return ErrPolicy
		}
		var res struct {
			Value *struct {
				Owner string
				Data  []string
			}
		}
		if err := p.rpcCall(ctx, "getAccountInfo", []any{l.AccountKey.String(), map[string]string{"encoding": "base64", "commitment": "finalized"}}, &res); err != nil {
			return err
		}
		if res.Value == nil || res.Value.Owner != sol.AddressLookupTableProgramID.String() || len(res.Value.Data) != 2 || res.Value.Data[1] != "base64" {
			return ErrPolicy
		}
		b, err := base64.StdEncoding.DecodeString(res.Value.Data[0])
		if err != nil || len(b) < 56 || (len(b)-56)%32 != 0 || len(b) > 56+256*32 || binary.LittleEndian.Uint32(b) != 1 || binary.LittleEndian.Uint64(b[4:]) != math.MaxUint64 {
			return ErrPolicy
		}
		var keys sol.PublicKeySlice
		for i := 56; i < len(b); i += 32 {
			keys = append(keys, sol.PublicKeyFromBytes(b[i:i+32]))
		}
		tables[l.AccountKey] = keys
	}
	if len(tables) > 0 {
		return m.SetAddressTables(tables)
	}
	return nil
}
func minimumOutput(out uint64, slippage uint16) uint64 {
	scale := 10000 - uint64(slippage)
	return (out/10000)*scale + (out%10000)*scale/10000
}
func validateMessage(a Approval, o Order, tx *sol.Transaction) error {
	m := &tx.Message
	if m.AccountKeys[0] != a.Payer || len(o.RoutePlan) != 1 {
		return ErrPolicy
	}
	hop := o.RoutePlan[0].SwapInfo
	if hop.AmmKey != a.Pool.String() || hop.InputMint != a.InputMint.String() || hop.OutputMint != a.OutputMint.String() {
		return ErrPolicy
	}
	keys, err := m.GetAllKeys()
	if err != nil || len(keys) > 256 {
		return ErrPolicy
	}
	expected, err := a.accounts()
	if err != nil {
		return err
	}
	// The owner token accounts cannot double as pool vaults or programs.
	for _, account := range []sol.PublicKey{expected[2], expected[3], expected[7]} {
		for _, other := range []sol.PublicKey{a.Payer, a.InputMint, a.OutputMint, a.Pool, a.Authority, a.SourceVault, a.DestinationVault, a.PoolMint, a.PoolFee, router, sol.TokenSwapProgramID, sol.TokenProgramID} {
			if account == other {
				return ErrPolicy
			}
		}
	}
	allowed := map[sol.PublicKey]bool{}
	for _, account := range expected {
		allowed[account] = true
	}
	if len(m.Instructions) > 1 {
		allowed[sol.ComputeBudget] = true
	}
	writable := map[sol.PublicKey]bool{a.Payer: true, expected[2]: true, expected[3]: true, a.SourceVault: true, a.DestinationVault: true, a.PoolMint: true, a.PoolFee: true}
	seen := map[sol.PublicKey]bool{}
	for _, key := range keys {
		if seen[key] || !allowed[key] {
			return ErrPolicy
		}
		seen[key] = true
		w, e := m.IsWritable(key)
		if e != nil || w != writable[key] {
			return ErrPolicy
		}
	}
	if len(m.Instructions) == 0 || len(m.Instructions) > 3 {
		return ErrPolicy
	}
	seenBudget := map[byte]bool{}
	for i, ix := range m.Instructions {
		if int(ix.ProgramIDIndex) >= len(m.AccountKeys) || int(ix.ProgramIDIndex) >= len(keys) {
			return ErrPolicy
		}
		program := keys[ix.ProgramIDIndex]
		d := ix.Data
		if i < len(m.Instructions)-1 {
			if program != sol.ComputeBudget || len(ix.Accounts) != 0 || len(d) == 0 || seenBudget[d[0]] {
				return ErrPolicy
			}
			switch d[0] {
			case 2:
				if len(d) != 5 || binary.LittleEndian.Uint32(d[1:]) > 1_400_000 {
					return ErrPolicy
				}
			case 3:
				if len(d) != 9 || binary.LittleEndian.Uint64(d[1:]) > 100_000 {
					return ErrPolicy
				}
			default:
				return ErrPolicy
			}
			seenBudget[d[0]] = true
			continue
		}
		disc := sha256.Sum256([]byte("global:route"))
		if program != router || len(ix.Accounts) != len(expected) || len(d) != 35 || !bytes.Equal(d[:8], disc[:8]) || !bytes.Equal(d[8:16], []byte{1, 0, 0, 0, 3, 100, 0, 1}) || d[34] != 0 {
			return ErrPolicy
		}
		for j, k := range ix.Accounts {
			if int(k) >= len(keys) || keys[k] != expected[j] {
				return ErrPolicy
			}
		}
		amount := binary.LittleEndian.Uint64(d[16:24])
		out := binary.LittleEndian.Uint64(d[24:32])
		bps := binary.LittleEndian.Uint16(d[32:34])
		quote, e := strconv.ParseInt(o.OutAmount, 10, 64)
		min, e2 := strconv.ParseInt(o.OtherAmountThreshold, 10, 64)
		if e != nil || e2 != nil || quote <= 0 || amount != uint64(a.Input) || out != uint64(quote) || int(bps) != o.SlippageBps || bps > 100 || min < a.Minimum {
			return ErrPolicy
		}
		// Floor the output independently without overflowing the multiplication.
		guaranteed := minimumOutput(out, bps)
		if guaranteed < uint64(a.Minimum) || guaranteed < uint64(min) {
			return ErrPolicy
		}
	}
	return nil
}
func (p localProvider) validate(ctx context.Context, a Approval, o Order, tx *sol.Transaction) error {
	if err := p.resolve(ctx, &tx.Message); err != nil {
		return err
	}
	if err := validateMessage(a, o, tx); err != nil {
		return err
	}
	if err := p.checkFeeAndBlockhash(ctx, a.FeeCap, o.LastValidBlockHeight, tx); err != nil {
		return err
	}
	var sim struct{ Value *struct{ Err jsonNull } }
	if err := p.rpcCall(ctx, "simulateTransaction", []any{o.Transaction, map[string]any{"encoding": "base64", "commitment": "confirmed", "sigVerify": false, "replaceRecentBlockhash": false}}, &sim); err != nil {
		return err
	}
	if sim.Value == nil || sim.Value.Err != explicitNull {
		return errors.New("simulation failed or incomplete")
	}
	return nil
}

func (p localProvider) checkFeeAndBlockhash(ctx context.Context, feeCap int64, heightLimit uint64, tx *sol.Transaction) error {
	var valid struct{ Value bool }
	if err := p.rpcCall(ctx, "isBlockhashValid", []any{tx.Message.RecentBlockhash.String(), map[string]string{"commitment": "confirmed"}}, &valid); err != nil {
		return err
	}
	var height uint64
	if err := p.rpcCall(ctx, "getBlockHeight", []any{map[string]string{"commitment": "confirmed"}}, &height); err != nil {
		return err
	}
	if !valid.Value || height == 0 || heightLimit <= height || heightLimit-height > 200 {
		return ErrPolicy
	}
	msg, err := tx.Message.MarshalBinary()
	if err != nil {
		return err
	}
	var fee struct{ Value *int64 }
	if err = p.rpcCall(ctx, "getFeeForMessage", []any{base64.StdEncoding.EncodeToString(msg), map[string]string{"commitment": "confirmed"}}, &fee); err != nil {
		return err
	}
	if fee.Value == nil || *fee.Value <= 0 || *fee.Value > feeCap {
		return ErrPolicy
	}
	return nil
}

type jsonNull int

const explicitNull jsonNull = 1

func (n *jsonNull) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*n = explicitNull
	} else {
		*n = 2
	}
	return nil
}

func privateGenesis(genesis string) bool {
	if _, err := sol.HashFromBase58(genesis); err != nil {
		return false
	}
	for _, network := range []string{"5eykt4UsFv8P8NJdTREpY1vzqKqZKvdp", "EtWTRABZaYq6iMfeYKouRu166VU2xqa1", "4uhcVJyU9pJkvQyS88uRDiswHXSCkY3z"} {
		if strings.HasPrefix(genesis, network) {
			return false
		}
	}

	return true
}
