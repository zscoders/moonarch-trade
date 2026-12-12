package httpapi

import (
	"context"
	"strings"
	"time"

	ws "github.com/fasthttp/websocket"
	"github.com/gofiber/fiber/v3"
	"github.com/valyala/fasthttp"
	"moonarch-backend/internal/workspace"
)

// The browser presents its existing HttpOnly operator cookie. This read-only
// route accepts only the configured terminal origin, including through the proxy.
func agentUpgrader(login GoogleAuth) ws.FastHTTPUpgrader {
	return ws.FastHTTPUpgrader{CheckOrigin: func(ctx *fasthttp.RequestCtx) bool {
		return login.origin != "" && string(ctx.Request.Header.Peek("Origin")) == login.origin
	}}
}

func agentSocket(store workspace.Store, login GoogleAuth) fiber.Handler {
	up := agentUpgrader(login)
	return func(c fiber.Ctx) error {
		var cursor workspace.AgentCursor
		initial := c.Query("after") == ""
		if !initial {
			var err error
			cursor, err = workspace.ParseAgentCursor(c.Query("after"))
			if err != nil {
				return invalidReplay(c)
			}
		}
		token := strings.Clone(c.Cookies(operatorCookie))
		return up.Upgrade(c.RequestCtx(), func(conn *ws.Conn) {
			defer conn.Close()
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			conn.SetReadLimit(512)
			go func() {
				defer stop()
				for {
					if _, _, err := conn.ReadMessage(); err != nil {
						return
					}
				}
			}()
			tick := time.NewTicker(750 * time.Millisecond)
			defer tick.Stop()
			var heartbeat, recheck time.Time
			for ctx.Err() == nil {
				query, cancel := context.WithTimeout(ctx, 3*time.Second)
				if time.Now().After(recheck) {
					account, err := login.account(query, token)
					if err != nil || !account.Operator {
						cancel()
						return
					}
					recheck = time.Now().Add(15 * time.Second)
				}
				events, next, more, err := store.AgentEvents(query, cursor, initial)
				if err != nil {
					cancel()
					return
				}
				scans, through, moreScans, err := store.AgentScans(query, cursor[10], initial || cursor[10] == 0)
				cancel()
				if err != nil {
					return
				}
				next[10] = through
				if initial || len(events) > 0 || len(scans) > 0 || time.Now().After(heartbeat) {
					_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
					if err := conn.WriteJSON(fiber.Map{"type": "paper.agents", "initial": initial, "cursor": next.String(), "events": events, "scans": scans}); err != nil {
						return
					}
					heartbeat = time.Now().Add(10 * time.Second)
				}
				cursor, initial = next, false
				if more || moreScans {
					continue
				}
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
				}
			}
		})
	}
}
