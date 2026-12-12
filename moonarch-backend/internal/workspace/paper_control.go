package workspace

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"moonarch-backend/internal/paper"
)

var ErrConflict = errors.New("paper command conflicts with current state")

type PaperCommand struct {
	Strategy string `json:"strategy,omitempty"`
	Session  string `json:"sessionId"`
	Key      string `json:"requestId"`
	Action   string `json:"action"`
	Expected int64  `json:"version,string"`
	Position int64  `json:"position,string,omitempty"`
}

func (s Store) Command(ctx context.Context, c PaperCommand) error {
	return (Simulator{s, c.Session}).paperWrite(ctx, func(tx *sql.Tx, e engineRow) error {
		switch e.Strategy {
		case "AR-Blitz/1", "AR-Sage/1", "AR-Hype/1", "AR-Hex/1", "AR-Ghost/1":
			return ErrConflict
		}
		if paper.IsAgent(e.Strategy) && c.Action != "pause" && c.Action != "resume" {
			return ErrConflict
		}
		if c.Session != e.ID || (c.Action != "set-strategy" && c.Strategy != "") {
			return ErrConflict
		}
		var same bool
		err := tx.QueryRowContext(ctx, `SELECT session_id=$1 AND command=$2 AND expected=$3 AND position_id=$4 AND strategy=$6 FROM paper_commands WHERE request_id=$5`, e.ID, c.Action, c.Expected, c.Position, c.Key, c.Strategy).Scan(&same)
		if err == nil {
			if same {
				return nil
			}
			return ErrConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if c.Action == "exit" {
			// Valuation ticks change position versions. An outstanding requested exit
			// remains idempotent via request_id; conflicting commands require refresh.
			res, err := tx.ExecContext(ctx, `UPDATE paper_positions SET exit_reason='OPERATOR_EXIT',next_check=now(),version=version+1 WHERE session_id=$1 AND id=$2 AND version=$3 AND state IN('OPEN','STRANDED') AND exit_reason=''`, e.ID, c.Position, c.Expected)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n != 1 {
				return ErrConflict
			}
		} else {
			if c.Expected != e.Version || c.Position != 0 {
				return ErrConflict
			}
			next, strategy := e.State, e.Strategy
			switch c.Action {
			case "set-strategy":
				if c.Strategy != paper.Policy && c.Strategy != paper.CandidatePolicy && c.Strategy != paper.SamplePolicy {
					return ErrConflict
				}
				strategy = c.Strategy
			case "resume":
				if e.Strategy == paper.Blitz24 {
					var ended bool
					if err = tx.QueryRowContext(ctx, "SELECT started_at+interval '24 hours'<=clock_timestamp() FROM paper_agent_v2 WHERE session_id=$1", e.ID).Scan(&ended); err != nil {
						return err
					}
					if ended {
						return ErrConflict
					}
				}
				if e.Fault != "" || !e.Heartbeat.Valid || time.Since(e.Heartbeat.Time) > 12*time.Second {
					return ErrConflict
				}
				if reason, err := capitalGate(ctx, tx, e.ID); err != nil {
					return err
				} else if reason != "" {
					return ErrConflict
				}
				if paper.IsAgent(e.Strategy) && e.State != "RUNNING" {
					if _, err = tx.ExecContext(ctx, `UPDATE paper_agent_v2 SET last_screen=greatest(last_screen,
        (SELECT coalesce(max(id),0) FROM token_security_snapshots)) WHERE session_id=$1`, e.ID); err != nil {
						return err
					}
				}
				next = "RUNNING"
			case "pause":
				next = "PAUSED"
			case "exit-only":
				next = "EXIT_ONLY"
			default:
				return ErrConflict
			}
			_, err = tx.ExecContext(ctx, "UPDATE paper_engine SET state=$1,strategy=$3,version=version+1 WHERE session_id=$2", next, e.ID, strategy)
			if err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO paper_commands(request_id,session_id,command,expected,position_id,strategy) VALUES($1,$2,$3,$4,$5,$6)`, c.Key, e.ID, c.Action, c.Expected, c.Position, c.Strategy); err != nil {
			return err
		}
		return event(ctx, tx, e, "COMMAND_"+c.Action, c.Position)
	})
}
