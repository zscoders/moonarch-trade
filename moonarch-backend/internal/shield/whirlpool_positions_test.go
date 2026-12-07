package shield

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	sol "github.com/gagliardetto/solana-go"
	"testing"
	"time"
)

func TestPermanentWhirlpoolLocksRequireCompleteBank(t *testing.T) {
	pool, mint := key(4), key(5)
	pos, _ := lockPDA("position", mint)
	lock, _ := PositionLockAddress(pos)
	account := func(name string, rawData []byte) *Account {
		disc := sha256.Sum256([]byte("account:" + name))
		copy(rawData, disc[:8])
		return &Account{Owner: WhirlpoolProgram, Data: raw([]string{base64.StdEncoding.EncodeToString(rawData), "base64"})}
	}
	data := make([]byte, 216)
	copy(data[8:], keyBytes(4))
	copy(data[40:], keyBytes(5))
	data[72] = 1
	lockData := make([]byte, 241)
	posKey := sol.MustPublicKeyFromBase58(pos)
	copy(lockData[8:], posKey[:])
	copy(lockData[40:], keyBytes(8))
	copy(lockData[72:], keyBytes(4))
	binary.LittleEndian.PutUint64(lockData[104:], 100)
	at := time.Unix(200, 0)
	inv := PositionInventory{Pool: pool, ScanSlot: 102, Positions: []string{pos}, Complete: true, At: at, Bank: Accounts{Slot: 102, Values: map[string]*Account{pos: account("Position", data), lock: account("LockConfig", lockData)}}}
	check := func(code string) {
		t.Helper()
		r := Report{Pool: pool, AsOf: at, Features: map[string]float64{}}
		positionChecks(&r, &inv, 100)
		if len(r.Gates) != 1 || r.Gates[0].Code != code {
			t.Fatal(r.Gates)
		}
	}
	check("WHIRLPOOL_POSITIONS_LOCKED")
	inv.Complete = false
	check("WHIRLPOOL_POSITION_LOCKS")
	inv.Complete = true
	inv.Bank.Slot++
	check("WHIRLPOOL_POSITION_LOCKS")
	inv.Bank.Slot--
	inv.Bank.Values[lock] = nil
	check("WHIRLPOOL_LOCK_UNPROVEN")
	delete(inv.Bank.Values, lock)
	check("WHIRLPOOL_POSITION_LOCKS")
	lockData[112] = 1
	inv.Bank.Values[lock] = account("LockConfig", lockData)
	check("WHIRLPOOL_POSITION_LOCKS")
}
func TestWhirlpoolActivityBindsDiscriminatorPoolAndVaults(t *testing.T) {
	c, e := fixture()
	p := PoolState{Base: c.Pair.BaseToken.Address, Quote: c.Pair.QuoteToken.Address, BaseVault: key(6), QuoteVault: key(7)}
	r := Report{Pool: c.Pair.PairAddress, AsOf: e.DecisionAt}
	tnx := &Trace{Slot: 10, BlockTime: e.DecisionAt.Unix()}
	tnx.Meta.Err = raw(nil)
	tnx.Transaction.Signatures = []string{"test"}
	for _, addr := range []string{p.BaseVault, p.QuoteVault} {
		tnx.Transaction.Message.AccountKeys = append(tnx.Transaction.Message.AccountKeys, struct {
			Pubkey string `json:"pubkey"`
		}{addr})
	}
	balance := func(idx int, mint, amount string) Balance {
		b := Balance{AccountIndex: &idx, Mint: mint}
		b.UiTokenAmount.Amount = amount
		return b
	}
	tnx.Meta.PreTokenBalances = []Balance{balance(0, p.Base, "100"), balance(1, p.Quote, "100")}
	tnx.Meta.PostTokenBalances = []Balance{balance(0, p.Base, "80"), balance(1, p.Quote, "120")}
	disc := sha256.Sum256([]byte("global:swap"))
	data := make([]byte, 42)
	copy(data, disc[:8])
	ix := Instruction{ProgramID: WhirlpoolProgram, Accounts: []string{SPL, key(2), r.Pool, key(3), p.BaseVault, key(5), p.QuoteVault}, Data: PublicKey(data)}
	tnx.Transaction.Message.Instructions = []Instruction{ix}
	check := func(want string) {
		t.Helper()
		r.Gates = nil
		whirlpoolActivity(&r, p, tnx, 10)
		if len(r.Gates) != 1 || r.Gates[0].Code != want {
			t.Fatal(r.Gates)
		}
	}
	check("WHIRLPOOL_SWAP_CHECKED")
	tnx.Transaction.Message.Instructions = append(tnx.Transaction.Message.Instructions, ix)
	check("WHIRLPOOL_ACTIVITY_UNVERIFIED")
	tnx.Transaction.Message.Instructions = tnx.Transaction.Message.Instructions[:1]
	tnx.Transaction.Message.Instructions[0].Accounts[4] = key(9)
	check("WHIRLPOOL_ACTIVITY_UNVERIFIED")
}
