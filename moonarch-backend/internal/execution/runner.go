package execution

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	sol "github.com/gagliardetto/solana-go"
)

type stored struct {
	State, Request, Signature, Hash string
	Wire                            []byte
	Height                          int64
	Created                         time.Time
}
type Runner struct {
	db       *sql.DB
	provider localProvider
}

func NewLocal(db *sql.DB, jupiter, rpc string) (*Runner, error) {
	p, err := newLocalProvider(jupiter, rpc)
	if err != nil {
		return nil, err
	}
	return &Runner{db, p}, nil
}

// Approval restores the immutable manifest used to settle an earlier intent.
func (r *Runner) Approval(ctx context.Context, id string) (Approval, error) {
	var a Approval
	var data []byte
	err := r.db.QueryRowContext(ctx, "SELECT approval FROM local_approvals WHERE id=$1", id).Scan(&data)
	if err == nil {
		err = json.Unmarshal(data, &a)
	}
	return a, err
}

// Run authorizes exactly one local intent. Repeating its ID only resumes that intent.
func (r *Runner) Run(ctx context.Context, a Approval, key ed25519.PrivateKey) (string, error) {
	var signer MessageSigner
	if len(key) == ed25519.PrivateKeySize {
		signer = fileSigner{key}
	}
	return r.RunWithSigner(ctx, a, signer)
}

type fileSigner struct{ key ed25519.PrivateKey }

func (s fileSigner) PublicKey() sol.PublicKey {
	return sol.PublicKeyFromBytes(s.key.Public().(ed25519.PublicKey))
}
func (s fileSigner) Sign(_ context.Context, message []byte) ([]byte, error) {
	return ed25519.Sign(s.key, message), nil
}

// MessageSigner is used only after the runner validates the approved local transaction.
type MessageSigner interface {
	PublicKey() sol.PublicKey
	Sign(context.Context, []byte) ([]byte, error)
}

func (r *Runner) RunWithSigner(ctx context.Context, a Approval, signer MessageSigner) (string, error) {
	if err := a.check(); err != nil {
		return "", err
	}
	var genesis string
	if err := r.provider.rpcCall(ctx, "getGenesisHash", nil, &genesis); err != nil {
		return "", err
	}
	if genesis != a.Genesis {
		return "", ErrPolicy
	}
	b, err := json.Marshal(a)
	if err != nil {
		return "", err
	}
	digest := hashBytes(b)
	// Commit the operator intent before requesting an order or using the key.
	if signer != nil && signer.PublicKey() == a.Payer && time.Now().Before(a.Expires) && time.Until(a.Expires) <= 5*time.Minute {
		_, err = r.db.ExecContext(ctx, "INSERT INTO local_approvals(id,policy_hash,approval) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", a.ID, digest, b)
		if err != nil {
			return "", err
		}
	}
	var original string
	if err = r.db.QueryRowContext(ctx, "SELECT policy_hash FROM local_approvals WHERE id=$1", a.ID).Scan(&original); err != nil {
		return "", err
	}
	if original != digest {
		return "", ErrPolicy
	}
	row, err := r.reserve(ctx, a, signer, digest)
	if err != nil {
		return "", err
	}
	if row.Hash != digest {
		return "", ErrPolicy
	}
	if row.State == "SIGNED" {
		// Claim the send durably before I/O. A crash from here is ambiguous, so
		// recovery only looks up the persisted signature.
		deadline := a.Expires
		if freshUntil := row.Created.Add(2 * time.Second); freshUntil.Before(deadline) {
			deadline = freshUntil
		}
		var claimed string
		// Check in the database and again after commit, since a row lock or
		// delayed acknowledgement can consume the remainder of the approval.
		err := r.db.QueryRowContext(ctx, `UPDATE local_execution
            SET state=CASE WHEN clock_timestamp() < $2 THEN 'UNKNOWN' ELSE 'FAILED' END
            WHERE id=$1 AND state='SIGNED' RETURNING state`, a.ID, deadline).Scan(&claimed)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
		if claimed == "UNKNOWN" {
			if !time.Now().Before(deadline) {
				_, err = r.db.ExecContext(ctx, "UPDATE local_execution SET state='FAILED', submit_observation='EXPIRED_BEFORE_SEND' WHERE id=$1 AND state='UNKNOWN'", a.ID)
				if err != nil {
					return "UNKNOWN", err
				}
			} else {
				var result struct{ Status, Signature string }
				// Even a Success is provisional until finalized RPC balances match.
				sendCtx, stopSend := context.WithDeadline(ctx, deadline)
				submitErr := r.provider.jupiter.call(sendCtx, "POST", "/swap/v2/execute", map[string]string{"signedTransaction": base64.StdEncoding.EncodeToString(row.Wire), "requestId": row.Request, "lastValidBlockHeight": strconv.FormatInt(row.Height, 10)}, &result)
				stopSend()
				observation := "AMBIGUOUS"
				if submitErr == nil {
					switch {
					case result.Signature != "" && result.Signature != row.Signature:
						observation = "SIGNATURE_MISMATCH"
					case result.Status == "Success" && result.Signature == row.Signature:
						observation = "ACCEPTED"
					case result.Status == "Failed":
						observation = "REPORTED_FAILURE"
					}
				}
				if _, err = r.db.ExecContext(ctx, "UPDATE local_execution SET submit_observation=$2 WHERE id=$1", a.ID, observation); err != nil {
					return "UNKNOWN", err
				}
			}
		}
	}
	if err = r.db.QueryRowContext(ctx, "SELECT state FROM local_execution WHERE id=$1", a.ID).Scan(&row.State); err != nil {
		return "", err
	}
	if row.State != "UNKNOWN" {
		return row.State, nil
	}
	state, err := r.reconcile(ctx, a, row)
	if errors.Is(err, ErrPending) {
		return "UNKNOWN", nil
	}
	return state, err
}

func (r *Runner) reserve(ctx context.Context, a Approval, signer MessageSigner, digest string) (stored, error) {
	var row stored
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return row, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,5))", a.Genesis+a.Payer.String()); err != nil {
		return row, err
	}
	err = tx.QueryRowContext(ctx, "SELECT state,request_id,signature,policy_hash,wire,last_height,created_at FROM local_execution WHERE id=$1", a.ID).Scan(&row.State, &row.Request, &row.Signature, &row.Hash, &row.Wire, &row.Height, &row.Created)
	if err == nil {
		return row, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return row, err
	}
	if signer == nil || signer.PublicKey() != a.Payer || !time.Now().Before(a.Expires) || time.Until(a.Expires) > 5*time.Minute {
		return row, ErrPolicy
	}
	var permitted bool
	err = tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM local_execution WHERE genesis=$1 AND payer=$2 AND state IN ('UNKNOWN','SIGNED','MISMATCH')) AND
 coalesce((SELECT sum(input_units) FROM local_execution WHERE genesis=$1 AND payer=$2 AND input_mint=$3 AND state<>'FAILED' AND created_at>=date_trunc('day',now(),'UTC')),0)+$4::bigint<=$5::bigint AND
 coalesce((SELECT sum(coalesce(r.fee_lamports, CASE WHEN i.state='FAILED' THEN 0 ELSE i.fee_cap END))
 FROM local_execution i LEFT JOIN local_execution_receipts r ON r.intent=i.id
 WHERE i.genesis=$1 AND i.payer=$2 AND i.created_at>=date_trunc('day',now(),'UTC')),0)+$6::bigint<=$7::bigint`, a.Genesis, a.Payer.String(), a.InputMint.String(), a.Input, a.DailyInputCap, a.FeeCap, a.DailyFeeCap).Scan(&permitted)
	if err != nil {
		return row, err
	}
	if !permitted {
		return row, ErrPolicy
	}
	started := time.Now()
	o, err := r.provider.jupiter.order(ctx, a.Payer.String(), a.InputMint.String(), a.OutputMint.String(), a.Input)
	if err != nil {
		return row, err
	}
	wire, _, err := decode(o.Transaction)
	if err != nil {
		return row, err
	}
	if err = r.provider.validate(ctx, a, o, wire); err != nil {
		return row, err
	}
	if time.Since(started) > 2*time.Second || !time.Now().Before(a.Expires) {
		return row, ErrPolicy
	}
	msg, err := wire.Message.MarshalBinary()
	if err != nil {
		return row, err
	}
	deadline := minTime(started.Add(2*time.Second), a.Expires)
	signCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	sig, err := signer.Sign(signCtx, msg)
	if err != nil {
		return row, err
	}
	if signCtx.Err() != nil || !time.Now().Before(deadline) || !ed25519.Verify(a.Payer[:], msg, sig) {
		return row, ErrPolicy
	}
	copy(wire.Signatures[0][:], sig)
	row = stored{State: "SIGNED", Hash: digest, Signature: wire.Signatures[0].String(), Request: o.RequestID, Height: int64(o.LastValidBlockHeight), Created: started.UTC()}
	row.Wire, err = wire.MarshalBinary()
	if err != nil {
		return row, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO local_execution(id,payer,genesis,policy_hash,input_mint,output_mint,input_units,min_output,fee_cap,state,request_id,signature,wire,last_height,created_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,'SIGNED',$10,$11,$12,$13,$14)`, a.ID, a.Payer.String(), a.Genesis, digest, a.InputMint.String(), a.OutputMint.String(), a.Input, a.Minimum, a.FeeCap, row.Request, row.Signature, row.Wire, row.Height, row.Created)
	if err != nil {
		return row, err
	}
	return row, tx.Commit()
}

type tokenBalance struct {
	AccountIndex  *int
	Mint, Owner   string
	UiTokenAmount struct{ Amount string }
}
type metadata struct {
	Err                                 jsonNull
	Fee                                 *int64
	PreBalances, PostBalances           []uint64
	PreTokenBalances, PostTokenBalances []tokenBalance
	LoadedAddresses                     struct{ Writable, Readonly []sol.PublicKey }
}
type chainRecord struct {
	Slot        int64
	Transaction []string
	Meta        *metadata
}

func deltas(a Approval, storedWire []byte, v chainRecord) (string, int64, int64, int64, error) {
	m := v.Meta
	if v.Slot <= 0 || len(v.Transaction) != 2 || v.Transaction[1] != "base64" || m == nil || m.Err == 0 || m.Fee == nil || *m.Fee < 0 {
		return "", 0, 0, 0, ErrPending
	}
	raw, err := base64.StdEncoding.DecodeString(v.Transaction[0])
	if err != nil || !bytes.Equal(raw, storedWire) {
		return "MISMATCH", 0, 0, 0, nil
	}
	tx, err := sol.TransactionFromBytes(raw)
	if err != nil {
		return "", 0, 0, 0, err
	}
	var writable, readonly int
	for _, lookup := range tx.Message.AddressTableLookups {
		writable += len(lookup.WritableIndexes)
		readonly += len(lookup.ReadonlyIndexes)
	}
	if len(m.LoadedAddresses.Writable) != writable || len(m.LoadedAddresses.Readonly) != readonly {
		return "MISMATCH", 0, 0, 0, nil
	}
	keys := append(append(append(sol.PublicKeySlice{}, tx.Message.AccountKeys...), m.LoadedAddresses.Writable...), m.LoadedAddresses.Readonly...)
	fee := *m.Fee
	if fee > a.FeeCap || len(m.PreBalances) != len(keys) || len(m.PostBalances) != len(keys) || m.PreBalances[0] < m.PostBalances[0] || m.PreBalances[0]-m.PostBalances[0] != uint64(fee) {
		return "MISMATCH", 0, 0, 0, nil
	}
	accounts, err := a.accounts()
	if err != nil {
		return "", 0, 0, 0, err
	}
	balance := func(rows []tokenBalance, account, mint sol.PublicKey) (int64, bool) {
		var found bool
		var n int64
		for _, b := range rows {
			if b.AccountIndex == nil || *b.AccountIndex < 0 || *b.AccountIndex >= len(keys) {
				return 0, false
			}
			if keys[*b.AccountIndex] != account {
				continue
			}
			if found || b.Owner != a.Payer.String() || b.Mint != mint.String() {
				return 0, false
			}
			var e error
			n, e = strconv.ParseInt(b.UiTokenAmount.Amount, 10, 64)
			if e != nil || n < 0 {
				return 0, false
			}
			found = true
		}
		return n, found
	}
	in0, b1 := balance(m.PreTokenBalances, accounts[2], a.InputMint)
	in1, b2 := balance(m.PostTokenBalances, accounts[2], a.InputMint)
	out0, b3 := balance(m.PreTokenBalances, accounts[3], a.OutputMint)
	out1, b4 := balance(m.PostTokenBalances, accounts[3], a.OutputMint)
	if !b1 || !b2 || !b3 || !b4 {
		return "MISMATCH", 0, 0, 0, nil
	}
	spent, received := in0-in1, out1-out0
	if m.Err != explicitNull {
		if spent == 0 && received == 0 {
			return "FAILED", 0, 0, fee, nil
		}
		return "MISMATCH", 0, 0, 0, nil
	}
	// Bind the receipt to the signed floor as well as the operator minimum.
	if len(tx.Message.Instructions) == 0 {
		return "MISMATCH", 0, 0, 0, nil
	}
	route := tx.Message.Instructions[len(tx.Message.Instructions)-1].Data
	if len(route) != 35 {
		return "MISMATCH", 0, 0, 0, nil
	}
	floor := minimumOutput(binary.LittleEndian.Uint64(route[24:]), binary.LittleEndian.Uint16(route[32:]))
	if spent != a.Input || received < a.Minimum || uint64(received) < floor {
		return "MISMATCH", 0, 0, 0, nil
	}
	return "RECONCILED", spent, received, fee, nil
}
func (r *Runner) reconcile(ctx context.Context, a Approval, row stored) (string, error) {
	var v chainRecord
	err := r.provider.rpcCall(ctx, "getTransaction", []any{row.Signature, map[string]any{"commitment": "finalized", "encoding": "base64", "maxSupportedTransactionVersion": 0}}, &v)
	if err != nil {
		return "UNKNOWN", err
	}
	state, spent, received, fee, err := deltas(a, row.Wire, v)
	if err != nil {
		return "UNKNOWN", err
	}
	dbtx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer dbtx.Rollback()
	var current string
	if err = dbtx.QueryRowContext(ctx, "SELECT state FROM local_execution WHERE id=$1 FOR UPDATE", a.ID).Scan(&current); err != nil {
		return "", err
	}
	if current != "UNKNOWN" {
		return current, dbtx.Commit()
	}
	if state != "MISMATCH" {
		_, err = dbtx.ExecContext(ctx, "INSERT INTO local_execution_receipts VALUES($1,$2,$3,$4,$5,$6)", a.ID, row.Signature, v.Slot, spent, received, fee)
		if err != nil {
			return "", fmt.Errorf("record receipt: %w", err)
		}
	}
	_, err = dbtx.ExecContext(ctx, "UPDATE local_execution SET state=$2 WHERE id=$1", a.ID, state)
	if err != nil {
		return "", err
	}
	return state, dbtx.Commit()
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
