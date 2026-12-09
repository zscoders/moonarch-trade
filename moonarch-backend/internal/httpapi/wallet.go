package httpapi

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"strconv"
	"time"

	"moonarch-backend/internal/execution"
	"moonarch-backend/internal/market"
	"moonarch-backend/internal/shield"
	"moonarch-backend/internal/workspace"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type walletInput struct {
	Action, Address, ID, Signature, Mode string
	Plan                                 workspace.WalletTradePlan
	Signed                               []byte
	Revision                             int64
	Limits                               execution.SwapLimits
	Ciphertext                           []byte
}

func shadowAddress(ctx context.Context, db *sql.DB) (string, error) {
	var address string
	err := db.QueryRowContext(ctx, "SELECT address FROM shadow_wallet WHERE singleton").Scan(&address)
	if !errors.Is(err, sql.ErrNoRows) {
		return address, err
	}
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	_, err = db.ExecContext(ctx, "INSERT INTO shadow_wallet VALUES(true,$1) ON CONFLICT DO NOTHING", shield.PublicKey(public))
	if err != nil {
		return "", err
	}
	err = db.QueryRowContext(ctx, "SELECT address FROM shadow_wallet WHERE singleton").Scan(&address)
	return address, err
}
func walletRoutes(app *fiber.App, s workspace.Store, key, publicOrigin string, vault *execution.VaultMarket, keeperReady bool) {
	signer, signerErr := execution.SwapClientFromEnv()
	enabled := os.Getenv("MOONARCH_PHANTOM_MAINNET_ENABLED") == "true"
	venue, venueErr := execution.NewPhantomMarket(os.Getenv("JUPITER_API_KEY"), os.Getenv("MOONARCH_SOLANA_RPC_URL"))
	quotes := market.Jupiter{Client: &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, APIKey: os.Getenv("JUPITER_API_KEY")}
	group := app.Group("/v1/wallet", func(c fiber.Ctx) error {
		if !tokenOK(c.Get("X-Moonarch-Control"), key) || publicOrigin == "" || c.Get("X-Wallet-Origin") != publicOrigin {
			return c.SendStatus(403)
		}
		return c.Next()
	})
	group.Get("/balances", func(c fiber.Ctx) error {
		if mode := c.Query("mode"); mode != "PAPER" && mode != "SHADOW" {
			return c.SendStatus(403)
		}
		page, err := strconv.Atoi(c.Query("page", "1"))
		if err != nil || page < 1 || page > 2147483647 {
			return c.SendStatus(400)
		}
		ctx, cancel := context.WithTimeout(c.Context(), 5*time.Second)
		defer cancel()
		address, err := s.Identity(ctx, c.Locals("account").(workspace.Account).Subject, c.Get("X-Wallet-Origin"), c.Get("X-Wallet-Session"))
		if err != nil {
			return unavailable(c)
		}
		if address == "" {
			return c.SendStatus(401)
		}
		balances, err := market.ReadWalletBalances(ctx, address, os.Getenv("HELIUS_API_KEY"), page)
		if err != nil {
			return unavailable(c)
		}
		return c.JSON(balances)
	})
	group.Get("", func(c fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.Context(), 3*time.Second)
		defer cancel()
		address, err := s.Identity(ctx, c.Locals("account").(workspace.Account).Subject, c.Get("X-Wallet-Origin"), c.Get("X-Wallet-Session"))
		if err != nil {
			return unavailable(c)
		}
		if mode := c.Query("mode"); mode != "PAPER" && mode != "SHADOW" {
			return c.SendStatus(403)
		}
		account := c.Locals("account").(workspace.Account)
		var signerLimits *execution.SwapLimits
		var wallets []managedWallet
		multiWallet := signerErr == nil && signer != nil && signer.Multi
		if multiWallet {
			listCtx, done := context.WithTimeout(ctx, time.Second)
			wallets, err = managedWallets(listCtx, s, signer, account.Subject)
			done()
			if err != nil {
				wallets = nil
			}
		}
		walletSigner := signer.ForWallet(account.Subject, address)
		signerConfigured := signerErr == nil && walletSigner != nil
		if signerConfigured {
			signerContext, cancelSigner := context.WithTimeout(ctx, 500*time.Millisecond)
			limits, e := walletSigner.Limits(signerContext)
			cancelSigner()
			if e == nil {
				signerLimits = &limits
			} else {
				signerConfigured = false
			}
		}
		var history []workspace.PhantomFill
		var plan *workspace.WalletTradePlan
		if address != "" {
			history, err = s.PhantomHistory(ctx, account.Subject, address)
			if err != nil {
				return unavailable(c)
			}
			plan, err = s.WalletTradePlan(ctx, account.Subject, address)
			if err != nil {
				return unavailable(c)
			}
		}
		if !account.Operator {
			if address == "" {
				return c.JSON(fiber.Map{"mode": c.Query("mode"), "address": address, "multiWallet": multiWallet, "managedWallets": wallets})
			}
			return c.JSON(fiber.Map{"mode": c.Query("mode"), "address": address, "vaultConfigured": vault != nil, "phantomMainnet": enabled && venueErr == nil, "phantomHistory": history, "tradePlan": plan, "signerConfigured": signerConfigured, "signerLimits": signerLimits, "multiWallet": multiWallet, "managedWallets": wallets})
		}
		watch, err := shadowAddress(ctx, s.DB)
		if err != nil {
			return unavailable(c)
		}
		var preview *execution.Preview
		if c.Query("mode") == "SHADOW" {
			var p execution.Preview
			err = s.DB.QueryRowContext(ctx, `SELECT CASE WHEN status='PENDING' AND created_at<now()-interval '10 seconds' THEN 'INTERRUPTED' ELSE status END,
CASE WHEN status='PENDING' AND created_at<now()-interval '10 seconds' THEN 'PREVIEW_INTERRUPTED' ELSE reason END,request_id,message_hash,min_out,version FROM shadow_orders ORDER BY created_at DESC LIMIT 1`).Scan(&p.Status, &p.Reason, &p.Request, &p.Hash, &p.Minimum, &p.Format)
			if err == nil {
				preview = &p
			} else if !errors.Is(err, sql.ErrNoRows) {
				return unavailable(c)
			}
		}
		recent := make([]fiber.Map, 0, 5)
		rows, err := s.DB.QueryContext(ctx, `SELECT i.id::text,i.state,i.signature,r.input_spent::text,r.output_received::text,r.fee_lamports::text FROM local_execution i LEFT JOIN local_execution_receipts r ON r.intent=i.id ORDER BY i.created_at DESC LIMIT 5`)
		if err != nil {
			return unavailable(c)
		}
		defer rows.Close()
		for rows.Next() {
			var id, state, sig string
			var spent, out, fee *string
			if err = rows.Scan(&id, &state, &sig, &spent, &out, &fee); err != nil {
				return unavailable(c)
			}
			recent = append(recent, fiber.Map{"id": id, "state": state, "signature": sig, "spent": spent, "received": out, "fee": fee})
		}
		if err = rows.Err(); err != nil {
			return unavailable(c)
		}
		var deposit *execution.DepositBalance
		depositState := "UNCONFIGURED"
		if endpoint := os.Getenv("MOONARCH_PRIVATE_RPC"); endpoint != "" && address != "" {
			balance, err := execution.PrivateDepositBalance(ctx, endpoint, os.Getenv("MOONARCH_PRIVATE_GENESIS"), os.Getenv("MOONARCH_PRIVATE_PAYER"))
			if err == nil {
				deposit = &balance
				depositState = "FINALIZED"
			} else {
				depositState = "UNAVAILABLE"
			}
		}
		return c.JSON(fiber.Map{"depositState": depositState, "privateDeposit": deposit, "address": address, "vaultConfigured": vault != nil, "phantomMainnet": enabled && venueErr == nil, "phantomHistory": history, "tradePlan": plan, "signerConfigured": signerConfigured, "signerLimits": signerLimits, "multiWallet": multiWallet, "managedWallets": wallets, "watchAddress": watch, "preview": preview, "localExecutions": recent, "mode": c.Query("mode"), "policy": execution.Version})
	})
	group.Post("", func(c fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.Context(), 18*time.Second)
		defer cancel()
		var v walletInput
		if c.Bind().JSON(&v) != nil {
			return c.SendStatus(400)
		}
		account := c.Locals("account").(workspace.Account)
		origin := c.Get("X-Wallet-Origin")
		if v.Mode != "PAPER" && v.Mode != "SHADOW" {
			return c.SendStatus(403)
		}
		switch v.Action {
		case "signer-challenge", "signer-enroll":
			return signerEnrollment(ctx, c, s, signer, v, account.Subject, origin)
		case "stop-managed-wallet":
			// A Google session can stop only its own persisted plan, even when
			// Phantom is disconnected. Starting and policy changes need Phantom.
			result, err := s.SetPhantomPlan(ctx, account.Subject, v.Address, workspace.WalletTradePlan{}, false)
			if errors.Is(err, workspace.ErrPlanChanged) {
				return c.SendStatus(404)
			}
			if err != nil {
				return unavailable(c)
			}
			return c.JSON(result)
		case "vault-controls", "register-vault":
			return vaultControls(ctx, c, s, v, account, vault, keeperReady)
		case "start-autonomous", "start-phantom", "stop-phantom", "next-phantom", "accept-phantom":
			address, err := s.Identity(ctx, account.Subject, origin, c.Get("X-Wallet-Session"))
			if err != nil {
				return unavailable(c)
			}
			if address == "" || address != v.Address {
				return c.SendStatus(401)
			}
			if v.Action != "stop-phantom" && v.Action != "start-autonomous" && (!enabled || venueErr != nil) {
				return c.Status(403).JSON(fiber.Map{"code": "PHANTOM_MAINNET_DISABLED"})
			}
			if v.Action == "next-phantom" || v.Action == "accept-phantom" {
				plan, e := s.WalletTradePlan(ctx, account.Subject, address)
				if e != nil {
					return unavailable(c)
				}
				if plan != nil && plan.Autonomous {
					return c.SendStatus(409)
				}
			}
			var result any
			switch v.Action {
			case "start-autonomous", "start-phantom", "stop-phantom":
				v.Plan.Autonomous = v.Action == "start-autonomous"
				if v.Plan.Autonomous {
					walletSigner := signer.ForWallet(account.Subject, address)
					if signerErr != nil || walletSigner == nil {
						return c.SendStatus(403)
					}
					limits, e := walletSigner.Limits(ctx)
					if e != nil {
						return unavailable(c)
					}
					if v.Plan.Budget > limits.DailyBuy || limits.MaxBuy < 1_000_000 {
						return c.SendStatus(400)
					}
				}
				result, err = s.SetPhantomPlan(ctx, account.Subject, address, v.Plan, v.Action != "stop-phantom")
			case "next-phantom":
				result, err = s.NextPhantomSwap(ctx, account.Subject, address, v.Revision, quotes, venue)
			case "accept-phantom":
				if _, err = uuid.Parse(v.ID); err != nil || len(v.Signed) > 1232 {
					return c.SendStatus(400)
				}
				err = s.AcceptPhantomSwap(ctx, account.Subject, address, v.ID, v.Signed)
				result = fiber.Map{"status": "SIGNED"}
			}
			switch {
			case errors.Is(err, workspace.ErrPlanChanged):
				return c.Status(409).JSON(fiber.Map{"code": "PLAN_CHANGED"})
			case errors.Is(err, workspace.ErrTradePlan):
				return c.SendStatus(400)
			case errors.Is(err, execution.ErrPolicy):
				return c.Status(422).JSON(fiber.Map{"code": "SWAP_OUTSIDE_LIMITS"})
			case err != nil:
				return unavailable(c)
			}
			return c.JSON(result)
		case "challenge":
			challenge, err := s.Challenge(ctx, account.Subject, origin, v.Address)
			if errors.Is(err, workspace.ErrIdentity) {
				return c.SendStatus(400)
			}
			if err != nil {
				return unavailable(c)
			}
			return c.JSON(challenge)
		case "verify":
			sig, err := base64.StdEncoding.DecodeString(v.Signature)
			if err != nil {
				return c.SendStatus(400)
			}
			token, err := s.Login(ctx, account.Subject, origin, v.ID, sig)
			if errors.Is(err, workspace.ErrIdentity) {
				return c.Status(401).JSON(fiber.Map{"code": "LOGIN_PROOF_REJECTED"})
			}
			if err != nil {
				return unavailable(c)
			}
			return c.JSON(fiber.Map{"session": token})
		case "logout":
			if err := s.Logout(ctx, account.Subject, origin, c.Get("X-Wallet-Session")); err != nil {
				return unavailable(c)
			}
			return c.JSON(fiber.Map{"disconnected": true})
		case "preview":
			if !account.Operator || v.Mode != "SHADOW" {
				return c.SendStatus(403)
			}
			if _, err := uuid.Parse(v.ID); err != nil {
				return c.SendStatus(400)
			}
			watch, err := shadowAddress(ctx, s.DB)
			if err != nil {
				return unavailable(c)
			}
			// Reserve the idempotency key before GET /order. Crashes leave an explicit
			// interrupted preview, which has no signature or financial effect.
			res, err := s.DB.ExecContext(ctx, "INSERT INTO shadow_orders(id,status,reason) VALUES($1,'PENDING','AWAITING_PROVIDER') ON CONFLICT DO NOTHING", v.ID)
			if err != nil {
				return unavailable(c)
			}
			n, err := res.RowsAffected()
			if err != nil {
				return unavailable(c)
			}
			if n == 1 {
				p := execution.PreviewShadow(ctx, os.Getenv("JUPITER_API_KEY"), watch)
				save, done := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
				defer done()
				if _, err = s.DB.ExecContext(save, "UPDATE shadow_orders SET status=$2,reason=$3,request_id=$4,message_hash=$5,min_out=$6,version=$7 WHERE id=$1", v.ID, p.Status, p.Reason, p.Request, p.Hash, p.Minimum, p.Format); err != nil {
					return unavailable(c)
				}
			}
			return c.JSON(fiber.Map{"id": v.ID})
		default:
			return c.SendStatus(400)
		}
	})
}
