package httpapi

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"

	"github.com/gofiber/fiber/v3"
	"moonarch-backend/internal/execution"
	"moonarch-backend/internal/workspace"
)

type managedWallet struct {
	Address string                     `json:"address"`
	Limits  execution.SwapLimits       `json:"limits"`
	Plan    *workspace.WalletTradePlan `json:"plan"`
}

func managedWallets(ctx context.Context, s workspace.Store, signer *execution.SwapClient, subject string) ([]managedWallet, error) {
	limits, err := signer.Wallets(ctx, subject)
	if err != nil {
		return nil, err
	}
	result := make([]managedWallet, 0, len(limits))
	for _, limit := range limits {
		plan, err := s.WalletTradePlan(ctx, subject, limit.Wallet)
		if err != nil {
			return nil, err
		}
		result = append(result, managedWallet{limit.Wallet, limit, plan})
	}
	return result, nil
}
func signerEnrollment(ctx context.Context, c fiber.Ctx, s workspace.Store, signer *execution.SwapClient, v walletInput, subject, origin string) error {
	if signer == nil || !signer.Multi {
		return c.SendStatus(403)
	}
	address, err := s.Identity(ctx, subject, origin, c.Get("X-Wallet-Session"))
	if err != nil {
		return unavailable(c)
	}
	if address == "" || address != v.Address {
		return c.SendStatus(401)
	}
	// Legacy plans cannot be silently claimed by another Google account, even
	// when that account can sign with the same Phantom key.
	var owner string
	err = s.DB.QueryRowContext(ctx, "SELECT google_subject FROM wallet_trade_plans WHERE wallet=$1", address).Scan(&owner)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return unavailable(c)
	}
	if err == nil && owner != subject {
		return c.SendStatus(403)
	}
	var result any
	if v.Action == "signer-challenge" {
		v.Limits.Wallet = address
		result, err = signer.EnrollmentChallenge(ctx, subject, v.Limits)
	} else {
		signature, e := base64.StdEncoding.DecodeString(v.Signature)
		if e != nil || len(signature) != 64 || len(v.Ciphertext) > 512 {
			return c.SendStatus(400)
		}
		result, err = signer.Enroll(ctx, subject, execution.EnrollmentProof{Wallet: address, ID: v.ID, Signature: signature, Ciphertext: v.Ciphertext})
	}
	if errors.Is(err, execution.ErrPolicy) {
		return c.Status(422).JSON(fiber.Map{"code": "SIGNER_ENROLLMENT_REJECTED"})
	}
	if err != nil {
		return unavailable(c)
	}
	return c.JSON(result)
}
