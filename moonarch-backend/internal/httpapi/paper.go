package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"strconv"
	"strings"
	"time"

	ws "github.com/fasthttp/websocket"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"moonarch-backend/internal/workspace"
)

func tokenOK(got, key string) bool {
	return len(key) >= 32 && subtle.ConstantTimeCompare([]byte(got), []byte(key)) == 1
}
func deskError(c fiber.Ctx, err error) error {
	if errors.Is(err, workspace.ErrSession) {
		return c.Status(404).JSON(fiber.Map{"code": "SESSION_NOT_FOUND"})
	}
	if errors.Is(err, workspace.ErrConflict) {
		return c.Status(409).JSON(fiber.Map{"code": "STATE_CHANGED_OR_NOT_READY"})
	}
	if errors.Is(err, workspace.ErrCursor) {
		return invalidReplay(c)
	}
	return unavailable(c)
}
func paperRoutes(app *fiber.App, s workspace.Store, key string) {
	app.Get("/v1/ai/budget", func(c fiber.Ctx) error { return c.JSON(workspace.PaperBudget()) })
	session := func(c fiber.Ctx) (string, bool) {
		id := c.Query("sessionId")
		_, err := uuid.Parse(id)
		return id, err == nil
	}
	app.Get("/v1/portfolio/summary", func(c fiber.Ctx) error {
		id, ok := session(c)
		if !ok {
			return c.SendStatus(400)
		}
		ctx, cancel := context.WithTimeout(c.Context(), 3*time.Second)
		defer cancel()
		p, err := s.Portfolio(ctx, id)
		if err != nil {
			return deskError(c, err)
		}
		return c.JSON(p)
	})
	app.Get("/v1/auto-trade/lifecycle", func(c fiber.Ctx) error {
		id, ok := session(c)
		stage := c.Query("stage")
		after, err := strconv.ParseInt(c.Query("after", "0"), 10, 64)
		if !ok || err != nil || after < 0 || (stage != "ACTIVE" && stage != "CLOSED") {
			return c.SendStatus(400)
		}
		var through *int64
		if x := c.Query("through"); x != "" {
			n, err := strconv.ParseInt(x, 10, 64)
			if err != nil {
				return invalidReplay(c)
			}
			through = &n
		}
		ctx, cancel := context.WithTimeout(c.Context(), 3*time.Second)
		defer cancel()
		page, err := s.TradePage(ctx, id, stage, after, through)
		if err != nil {
			return deskError(c, err)
		}
		return c.JSON(page)
	})
	app.Post("/v1/auto-trade/command", func(c fiber.Ctx) error {
		if !tokenOK(c.Get("X-Moonarch-Control"), key) {
			return c.SendStatus(403)
		}
		var v workspace.PaperCommand
		if err := c.Bind().JSON(&v); err != nil {
			return c.SendStatus(400)
		}
		if _, err := uuid.Parse(v.Session); err != nil {
			return c.SendStatus(400)
		}
		if _, err := uuid.Parse(v.Key); err != nil || v.Expected < 1 {
			return c.SendStatus(400)
		}
		ctx, cancel := context.WithTimeout(c.Context(), 3*time.Second)
		defer cancel()
		if err := s.Command(ctx, v); err != nil {
			return deskError(c, err)
		}
		return c.JSON(fiber.Map{"accepted": true, "requestId": v.Key})
	})
	up := ws.FastHTTPUpgrader{Subprotocols: []string{"moonarch.v1"}}
	app.Get("/v1/ws", func(c fiber.Ctx) error {
		id, ok := session(c)
		if !ok {
			return c.SendStatus(400)
		}
		auth := false
		for _, proto := range strings.Split(c.Get("Sec-WebSocket-Protocol"), ",") {
			proto = strings.TrimSpace(proto)
			if strings.HasPrefix(proto, "auth.") && tokenOK(proto[5:], key) {
				auth = true
			}
		}
		if !auth {
			return c.SendStatus(403)
		}
		includeMarket := c.Query("market") == "1"
		includeScanner := c.Query("scanner") == "1"
		id = strings.Clone(id)
		return up.Upgrade(c.RequestCtx(), func(conn *ws.Conn) {
			defer conn.Close()
			done := make(chan struct{})
			conn.SetReadLimit(1024)
			go func() {
				defer close(done)
				for {
					if _, _, err := conn.ReadMessage(); err != nil {
						return
					}
				}
			}()
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			var sentAttempt, lastScanner time.Time
			var cursor workspace.ScannerCursor
			for {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				p, err := s.Portfolio(ctx, id)
				cancel()
				if err != nil {
					return
				}
				message := fiber.Map{"type": "portfolio.snapshot", "schemaVersion": 1, "sessionId": id, "mode": p.Mode, "sequence": strconv.FormatInt(p.Sequence, 10), "payload": p}
				if includeMarket {
					readCtx, stop := context.WithTimeout(context.Background(), time.Second)
					feed, err := s.LatestFeed(readCtx)
					stop()
					if err == nil && feed.LastAttempt != nil && !feed.LastAttempt.Equal(sentAttempt) {
						message["market"] = feed
						sentAttempt = *feed.LastAttempt
					}
				}
				if includeScanner {
					readCtx, stop := context.WithTimeout(context.Background(), 2*time.Second)
					next, scanErr := s.ScannerCursor(readCtx)
					if scanErr == nil && (next != cursor || time.Since(lastScanner) >= 15*time.Second) {
						if scan, err := s.ScreeningActivity(readCtx); err == nil {
							message["scanner"] = scan
							cursor = workspace.ScannerCursor{Screen: scan.Through, Discovery: scan.DiscoveryThrough}
							lastScanner = time.Now()
						}
					}
					stop()
				}
				conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
				if err = conn.WriteJSON(message); err != nil {
					return
				}
				select {
				case <-done:
					return
				case <-ticker.C:
				}
			}
		})
	})
}
