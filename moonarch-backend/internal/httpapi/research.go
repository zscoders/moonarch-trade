package httpapi

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/gofiber/fiber/v3"
	"moonarch-backend/internal/workspace"
)

func researchRead(s workspace.Store) fiber.Handler {
	return func(c fiber.Ctx) error {
		mode := c.Query("mode", "PAPER")
		if mode != "PAPER" && mode != "SHADOW" {
			return c.Status(403).JSON(fiber.Map{"code": "READ_ONLY_RESEARCH"})
		}
		id := c.Query("run")
		if id != "" {
			if _, err := hex.DecodeString(id); err != nil || len(id) != 64 {
				return c.SendStatus(400)
			}
		}
		ctx, cancel := context.WithTimeout(c.Context(), 3*time.Second)
		defer cancel()
		tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
		if err != nil {
			return unavailable(c)
		}
		defer tx.Rollback()
		var report, predictions, runs json.RawMessage
		err = tx.QueryRowContext(ctx, `SELECT id,report FROM research_runs WHERE $1='' OR id=$1 ORDER BY screen_through DESC,quote_through DESC,created_at DESC LIMIT 1`, id).Scan(&id, &report)
		if errors.Is(err, sql.ErrNoRows) {
			if id != "" {
				return c.SendStatus(404)
			}
			return c.JSON(fiber.Map{"mode": mode, "report": nil, "runs": []string{}, "predictions": []string{}})
		}
		if err != nil {
			return unavailable(c)
		}
		if err = tx.QueryRowContext(ctx, `SELECT coalesce(jsonb_agg(x ORDER BY created DESC),'[]') FROM
 (SELECT created_at created,jsonb_build_object('id',id,'createdAt',created_at,'screens',screen_through,'quotes',quote_through) x FROM research_runs ORDER BY created_at DESC LIMIT 15) r`).Scan(&runs); err != nil {
			return unavailable(c)
		}
		if err = tx.QueryRowContext(ctx, `SELECT coalesce(jsonb_agg(x ORDER BY screen_id DESC),'[]') FROM
 (SELECT screen_id,prediction||jsonb_build_object('screen',screen_id::text) x FROM research_predictions WHERE run_id=$1 ORDER BY screen_id DESC LIMIT 6) p`, id).Scan(&predictions); err != nil {
			return unavailable(c)
		}
		if err = tx.Commit(); err != nil {
			return unavailable(c)
		}
		return c.JSON(fiber.Map{"mode": mode, "report": report, "runs": runs, "predictions": predictions})
	}
}
