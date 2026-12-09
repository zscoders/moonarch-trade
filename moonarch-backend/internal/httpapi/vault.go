package httpapi

import (
	"context"
	"errors"

	sol "github.com/gagliardetto/solana-go"
	"github.com/gofiber/fiber/v3"
	"moonarch-backend/internal/execution"
	"moonarch-backend/internal/workspace"
)

func vaultControls(ctx context.Context, c fiber.Ctx, s workspace.Store, input walletInput, account workspace.Account, v *execution.VaultMarket, keeperReady bool) error {
	if v == nil {
		return c.SendStatus(404)
	}
	owner, err := s.Identity(ctx, account.Subject, c.Get("X-Wallet-Origin"), c.Get("X-Wallet-Session"))
	if err != nil {
		return unavailable(c)
	}
	if owner == "" || owner != input.Address {
		return c.SendStatus(401)
	}
	key, err := sol.PublicKeyFromBase58(owner)
	if err != nil {
		return c.SendStatus(400)
	}
	controls, err := v.Controls(ctx, key, keeperReady)
	if err != nil {
		return unavailable(c)
	}
	if input.Action == "register-vault" {
		if !controls.Start {
			return c.SendStatus(403)
		}
		err = s.RegisterVault(ctx, account.Subject, owner, controls.Program, controls.Address)
		if errors.Is(err, workspace.ErrPlanChanged) {
			return c.SendStatus(409)
		}
		if err != nil {
			return unavailable(c)
		}
	}
	activity, err := s.VaultActivity(ctx, account.Subject, controls.Address)
	if err != nil {
		return unavailable(c)
	}
	return c.JSON(fiber.Map{"controls": controls, "activity": activity})
}
