// Package shield evaluates archived public observations without I/O or a wall clock.
package shield

import (
	"encoding/json"
	"time"
)

const LegacyVersion = "ar-shield/1"
const WhirlpoolVersion = "ar-shield/2"
const PositionLockVersion = "ar-shield/3"
const FeeOffsetVersion = "ar-shield/4"
const CapBandVersion = "ar-shield/5"
const FundedDepthVersion = "ar-shield/6"
const Version = "ar-shield/7"
const WrappedSOL = "So11111111111111111111111111111111111111112"

func SupportsVersion(version string) bool {
	return version == LegacyVersion || version == WhirlpoolVersion || version == PositionLockVersion || version == FeeOffsetVersion || UsesCapBands(version)
}

const (
	SPL       = "TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA"
	Token2022 = "TokenzQdBNbLqP5VEhdkAS6EPFLC1PHnBqCXEpPxuEb"
	PumpSwap  = "pAMMBay6oceH9fJKBRHGP5D4bD4sWpmSwMn52FMfXEA"
	USDC      = "EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v"
)

type Candidate struct {
	Invalid    bool      `json:"invalidPayload,omitempty"`
	Sequence   int64     `json:"sequence,string"`
	ObservedAt time.Time `json:"observedAt"`
	Pair       Pair      `json:"pair"`
}
type Token struct {
	Address string `json:"address"`
	Symbol  string `json:"symbol,omitempty"`
}
type Pair struct {
	Volume        map[string]float64                      `json:"volume,omitempty"`
	MarketCap     *float64                                `json:"marketCap,omitempty"`
	PairCreatedAt int64                                   `json:"pairCreatedAt,omitempty"`
	PriceChange   map[string]float64                      `json:"priceChange,omitempty"`
	ChainID       string                                  `json:"chainId"`
	DexID         string                                  `json:"dexId"`
	PairAddress   string                                  `json:"pairAddress"`
	BaseToken     Token                                   `json:"baseToken"`
	QuoteToken    Token                                   `json:"quoteToken"`
	Liquidity     struct{ USD, Base, Quote *float64 }     `json:"liquidity"`
	Txns          map[string]struct{ Buys, Sells *int64 } `json:"txns"`
}
type Account struct {
	Owner      string          `json:"owner"`
	Data       json.RawMessage `json:"data"`
	Executable bool            `json:"executable"`
}
type Accounts struct {
	Slot   uint64              `json:"slot"`
	Values map[string]*Account `json:"values,omitempty"`
}
type Holder struct {
	Address, Owner, Amount string
	Delegate               string `json:"delegate,omitempty"`
	Delegated              string `json:"delegated,omitempty"`
}
type Holdings struct {
	Provider       string   `json:"provider,omitempty"`
	AddressSource  string   `json:"addressSource,omitempty"`
	SeedSnapshot   int64    `json:"seedSnapshot,string,omitempty"`
	MintSupplySlot uint64   `json:"mintSupplySlot,omitempty"`
	MintSupply     string   `json:"mintSupply,omitempty"`
	Slot           uint64   `json:"slot"`
	Mode           string   `json:"mode"`
	Rows           []Holder `json:"rows,omitempty"`
}
type TokenStats struct {
	OrganicScore *float64                                                                      `json:"organicScore,omitempty"`
	ID           string                                                                        `json:"id"`
	UpdatedAt    time.Time                                                                     `json:"updatedAt"`
	Stats1h      struct{ BuyVolume, SellVolume, BuyOrganicVolume, SellOrganicVolume *float64 } `json:"stats1h"`
}
type Quote struct {
	Order struct {
		InputMint, OutputMint, InAmount, OutAmount, OtherAmountThreshold, RequestID, SwapMode string
		PriceImpact                                                                           *float64
	} `json:"order"`
	ReceivedAt time.Time `json:"receivedAt"`
	Parent     string    `json:"parentRequestId,omitempty"`
}

// QuoteAttempt records the public quote-only request and original JSON body.
// A missing response distinguishes transport failures from a provider verdict.
type QuoteAttempt struct {
	Direction  string          `json:"direction"`
	InputMint  string          `json:"inputMint"`
	OutputMint string          `json:"outputMint"`
	Amount     string          `json:"amount"`
	Parent     string          `json:"parentRequestId,omitempty"`
	ReceivedAt time.Time       `json:"observedAt"`
	HTTPStatus int             `json:"httpStatus,omitempty"`
	Response   json.RawMessage `json:"response,omitempty"`
	Issue      string          `json:"issue,omitempty"`
}

type PriorSupply struct {
	Snapshot int64     `json:"snapshot,string"`
	Slot     uint64    `json:"slot"`
	AsOf     time.Time `json:"asOf"`
	Amount   string    `json:"amount"`
}
type Evidence struct {
	NativeReference    *NativeReference   `json:"nativeReference,omitempty"`
	WhirlpoolPositions *PositionInventory `json:"whirlpoolPositions,omitempty"`
	Prior              *PriorSupply       `json:"priorSupply,omitempty"`
	Trace              *Trace             `json:"trace,omitempty"`
	TraceProvider      string             `json:"traceProvider,omitempty"`
	DecisionAt         time.Time          `json:"decisionAt"`
	Pair               Pair               `json:"pair"`
	PairAt             time.Time          `json:"pairAt"`
	Chain              Accounts           `json:"chain"`
	HolderScanProvider string             `json:"holderScanProvider,omitempty"`
	ChainProvider      string             `json:"chainProvider,omitempty"`
	ChainAt            time.Time          `json:"chainAt"`
	Holders            Holdings           `json:"holders"`
	HoldersAt          time.Time          `json:"holdersAt"`
	Stats              TokenStats         `json:"stats"`
	ReverseAtMinimum   bool               `json:"reverseAtMinimum,omitempty"`
	JupiterResponses   []QuoteAttempt     `json:"jupiterResponses,omitempty"`
	Quotes             []Quote            `json:"quotes"`
	Issues             map[string]string  `json:"issues,omitempty"`
}
type Gate struct {
	Group  string `json:"group"`
	Status string `json:"status"`
	Code   string `json:"code"`
	Reason string `json:"reason"`
}
type Report struct {
	Mint        string             `json:"mint"`
	Pool        string             `json:"pool"`
	Symbol      string             `json:"symbol"`
	DEX         string             `json:"dex"`
	Sequence    int64              `json:"sequence,string"`
	Snapshot    int64              `json:"snapshot,string"`
	RuleVersion string             `json:"ruleVersion"`
	AsOf        time.Time          `json:"asOf"`
	Verdict     string             `json:"verdict"`
	Gates       []Gate             `json:"gates"`
	Features    map[string]float64 `json:"features"`
}

func (r *Report) gate(group, status, code, reason string) {
	r.Gates = append(r.Gates, Gate{group, status, code, reason})
	if status != "PASS" {
		r.Verdict = "BLOCK"
	}
}
func fresh(at, now time.Time, age time.Duration) bool {
	return !at.IsZero() && !at.After(now) && now.Sub(at) <= age
}
