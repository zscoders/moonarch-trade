package httpapi

import (
	"context"
	"errors"
	"time"

	"github.com/gofiber/fiber/v3"
	"moonarch-backend/internal/workspace"
)

func aiRoutes(app *fiber.App, a *workspace.AIIntegration, key string) {
	app.Get("/v1/ai/budget", func(c fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
		defer cancel()
		b, err := a.AIBudget(ctx)
		if err != nil {
			return unavailable(c)
		}
		return c.JSON(b)
	})
	group := app.Group("/v1/ai/integration", func(c fiber.Ctx) error {
		if !tokenOK(c.Get("X-Moonarch-Control"), key) {
			return c.Status(403).JSON(fiber.Map{"code": "LOCAL_OPERATOR_REQUIRED"})
		}
		return c.Next()
	})
	settings := func(c fiber.Ctx, expected int64) error {
		ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
		defer cancel()
		s, err := a.AISettings(ctx)
		if err != nil {
			return unavailable(c)
		}
		if expected != 0 && s.Revision != expected {
			return c.Status(409).JSON(fiber.Map{"code": "SETTINGS_CHANGED"})
		}
		return c.JSON(s)
	}
	group.Get("/", func(c fiber.Ctx) error { return settings(c, 0) })
	group.Post("/", func(c fiber.Ctx) error {
		var v struct {
			Action   string `json:"action"`
			Revision int64  `json:"revision"`
			APIKey   string `json:"apiKey"`
			Model    string `json:"model"`
			Enabled  bool   `json:"enabled"`
		}
		if err := c.Bind().JSON(&v); err != nil || v.Revision < 1 {
			return c.Status(400).JSON(fiber.Map{"code": "INVALID_AI_SETTINGS"})
		}
		ctx, cancel := context.WithTimeout(c.Context(), workspace.AIReviewTimeout)
		defer cancel()
		expected := v.Revision
		var err error
		switch v.Action {
		case "save":
			err = a.Save(ctx, v.Revision, v.APIKey, v.Model, v.Enabled)
			expected++
		case "test":
			var code string
			code, err = a.Test(ctx, v.Revision)
			if err == nil && code != "PASS" {
				return c.Status(422).JSON(fiber.Map{"code": code})
			}
		default:
			err = workspace.ErrAIConfig
		}
		switch {
		case errors.Is(err, workspace.ErrAIConfig):
			return c.Status(400).JSON(fiber.Map{"code": "INVALID_AI_SETTINGS"})
		case errors.Is(err, workspace.ErrConflict):
			return c.Status(409).JSON(fiber.Map{"code": "SETTINGS_CHANGED"})
		case errors.Is(err, workspace.ErrAIBudget):
			return c.Status(429).JSON(fiber.Map{"code": "BUDGET_REACHED"})
		case err != nil:
			return unavailable(c)
		}
		return settings(c, expected)
	})
}
