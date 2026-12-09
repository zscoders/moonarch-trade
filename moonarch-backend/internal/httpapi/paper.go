package httpapi

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	ws "github.com/fasthttp/websocket"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"moonarch-backend/internal/workspace"
)

// Reconnects and new event sequences always start with a complete snapshot.
func portfolioFrame(p workspace.Portfolio, previous *workspace.Portfolio) fiber.Map {
	kind := "portfolio.snapshot"
	if previous != nil && previous.Sequence == p.Sequence {
		kind = "portfolio.update"
		for _, field := range []struct {
			current *json.RawMessage
			last    json.RawMessage
		}{
			{&p.Rows, previous.Rows}, {&p.Recent, previous.Recent},
			{&p.Ledger, previous.Ledger}, {&p.History, previous.History},
			{&p.Decisions, previous.Decisions},
		} {
			if bytes.Equal(*field.current, field.last) {
				*field.current = nil
			}
		}
	}
	return fiber.Map{"type": kind, "schemaVersion": 1, "sessionId": p.Session, "mode": p.Mode, "sequence": strconv.FormatInt(p.Sequence, 10), "payload": p}
}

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
func paperRoutes(app *fiber.App, s workspace.Store, key string, login GoogleAuth) {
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
		compact := c.Query("compact") == "1"
		sessionToken := strings.Clone(c.Locals(operatorCookie).(string))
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
			var sentAttempt, lastScanner, checkSession time.Time
			var cursor workspace.ScannerCursor
			var previous *workspace.Portfolio
			for {
				if time.Now().After(checkSession) {
					account, err := login.account(context.Background(), sessionToken)
					if err != nil || !account.Operator {
						return
					}
					checkSession = time.Now().Add(15 * time.Second)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				p, err := s.Portfolio(ctx, id)
				cancel()
				if err != nil {
					return
				}
				message := portfolioFrame(p, previous)
				if compact {
					previous = &p
				}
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
