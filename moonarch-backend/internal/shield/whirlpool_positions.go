package shield

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"time"

	sol "github.com/gagliardetto/solana-go"
)

// PositionInventory records the result of a mint-independent position scan and
// a separate finalized, atomic read of the positive positions and their PDAs.
type PositionInventory struct {
	Pool      string    `json:"pool"`
	ScanSlot  uint64    `json:"scanSlot"`
	Complete  bool      `json:"complete"`
	Positions []string  `json:"positions"`
	Bank      Accounts  `json:"bank"`
	At        time.Time `json:"at"`
}

func whirlpoolBytes(a *Account, name string, size int) []byte {
	if a == nil || a.Executable || a.Owner != WhirlpoolProgram {
		return nil
	}
	var pair []string
	if json.Unmarshal(a.Data, &pair) != nil || len(pair) != 2 || pair[1] != "base64" {
		return nil
	}
	b, err := base64.StdEncoding.DecodeString(pair[0])
	disc := sha256.Sum256([]byte("account:" + name))
	if err != nil || len(b) != size || !bytes.Equal(b[:8], disc[:8]) {
		return nil
	}
	return b
}
func PositionFunded(a *Account, pool string) (bool, bool) {
	b := whirlpoolBytes(a, "Position", 216)
	if b == nil || PublicKey(b[8:40]) != pool || allZero(b[40:72]) {
		return false, false
	}
	return !allZero(b[72:88]), true
}
func lockPDA(seed string, key string) (string, bool) {
	pk, err := sol.PublicKeyFromBase58(key)
	if err != nil {
		return "", false
	}
	addr, _, err := sol.FindProgramAddress([][]byte{[]byte(seed), pk[:]}, sol.MustPublicKeyFromBase58(WhirlpoolProgram))
	return addr.String(), err == nil
}
func PositionLockAddress(key string) (string, bool) { return lockPDA("lock_config", key) }

func positionChecks(r *Report, i *PositionInventory, chainSlot uint64) {
	unknown := func() {
		r.gate("Pool", "UNKNOWN", "WHIRLPOOL_POSITION_LOCKS", "The full funded position inventory and its permanent locks could not be verified in one finalized bank.")
	}
	if i == nil || i.Pool != r.Pool || i.ScanSlot == 0 || i.ScanSlot < chainSlot || i.Bank.Slot < i.ScanSlot || !fresh(i.At, r.AsOf, 90*time.Second) || len(i.Positions) == 0 || len(i.Positions) > 48 {
		unknown()
		return
	}
	locked, unproven := 0, 0
	seen := map[string]bool{}
	for _, key := range i.Positions {
		if seen[key] {
			unknown()
			return
		}
		seen[key] = true
		a := i.Bank.Values[key]
		funded, ok := PositionFunded(a, r.Pool)
		if !ok || !funded {
			unknown()
			return
		}
		lockKey, ok := PositionLockAddress(key)
		if !ok {
			unknown()
			return
		}
		lock, exists := i.Bank.Values[lockKey]
		if !exists {
			unknown()
			return
		}
		if lock == nil {
			unproven++
			continue
		}
		b := whirlpoolBytes(lock, "LockConfig", 241)
		position := whirlpoolBytes(a, "Position", 216)
		canonical, ok := lockPDA("position", PublicKey(position[40:72]))
		if !ok || canonical != key || b == nil || PublicKey(b[8:40]) != key || allZero(b[40:72]) || PublicKey(b[72:104]) != r.Pool || binary.LittleEndian.Uint64(b[104:112]) == 0 || binary.LittleEndian.Uint64(b[104:112]) > uint64(r.AsOf.Unix()) || b[112] != 0 {
			unknown()
			return
		}
		locked++
	}
	r.Features["whirlpoolFundedPositionsSampled"] = float64(len(seen))
	r.Features["whirlpoolPermanentLocksSampled"] = float64(locked)
	if unproven > 0 {
		r.gate("Pool", "UNKNOWN", "WHIRLPOOL_LOCK_UNPROVEN", fmt.Sprintf("%d of %d sampled funded positions have no permanent Orca lock account.", unproven, len(seen)))
		return
	}
	if !i.Complete || i.Bank.Slot != i.ScanSlot {
		unknown()
		return
	}
	r.gate("Pool", "PASS", "WHIRLPOOL_POSITIONS_LOCKED", fmt.Sprintf("All %d funded positions carry verified permanent Orca locks at finalized slot %d.", locked, i.ScanSlot))
}
