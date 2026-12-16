package pgstate

// The store side of a run started by a person's answer (dispatch.AnswerStore, I-121): the questions' `start`, the trigger ledger's row of
// the asking session and the task's round counter. What must not come apart is one transaction: the claim (the row with the new session's
// id, the counter and the questions) and the decision (the row and the questions).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jfillman/autopilot/gateway/internal/dispatch"
	"github.com/jfillman/autopilot/gateway/internal/session"
)

var _ dispatch.AnswerStore = (*Inbox)(nil)

// undecided is the armed questions whose start is not final.
const undecided = "record->'start' IS NOT NULL AND record->'start'->>'state' NOT IN ('" + dispatch.StartStarted + "', '" + dispatch.StartNotStarted + "')"

// newStart is `start` with its status keys replaced by $2 and the others (input, round, max_rounds, read_at) kept.
const newStart = "((record->'start') - ARRAY['state','reason','message','session','run']) || $2::jsonb"

const setStart = "record = jsonb_set(record, '{start}', " + newStart + "), updated_at = now()"

func statusJSON(s dispatch.StartStatus, more map[string]any) ([]byte, error) {
	m := map[string]any{"state": s.State}
	for k, v := range map[string]string{"reason": s.Reason, "message": s.Message, "session": s.Session, "run": s.Run} {
		if v != "" {
			m[k] = v
		}
	}
	for k, v := range more {
		m[k] = v
	}
	return json.Marshal(m)
}

// Asked is AnswerStore.Asked.
func (i *Inbox) Asked(ctx context.Context, session string) ([]*dispatch.HumanRequest, error) {
	rows, err := i.st.Pool.Query(ctx, "SELECT record FROM gateway_human_requests WHERE session = $1 AND record->'start' IS NOT NULL ORDER BY record->>'created_at', id", session)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*dispatch.HumanRequest
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		r, err := loadRequest(raw)
		if err != nil {
			return nil, err // a question that cannot be read is not guessed about: no run starts on part of the answers
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Unstarted is AnswerStore.Unstarted.
func (i *Inbox) Unstarted(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := i.st.Pool.Query(ctx, "SELECT DISTINCT session FROM gateway_human_requests WHERE (status = 'answered' OR (status = 'pending' AND expires_at > $1)) AND "+
		undecided+" ORDER BY session", now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// Rounds is AnswerStore.Rounds.
func (i *Inbox) Rounds(ctx context.Context, tasks []string) (map[string]int, error) {
	rows, err := i.st.Pool.Query(ctx, "SELECT task_id, rounds FROM gateway_task_rounds WHERE task_id = ANY($1)", tasks)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var t string
		var n int
		if err := rows.Scan(&t, &n); err != nil {
			return nil, err
		}
		out[t] = n
	}
	return out, rows.Err()
}

// Claim is AnswerStore.Claim.
func (i *Inbox) Claim(ctx context.Context, c dispatch.StartClaim) (string, int, error) {
	tx, err := i.st.Pool.Begin(ctx)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	tag, err := tx.Exec(ctx, "INSERT INTO gateway_trigger_launches (agent, key, via, state, session, claimed_at) VALUES ($1, $2, 'answer', 'claimed', $3, $4) "+
		"ON CONFLICT (agent, key) DO NOTHING", c.Agent, c.Key, c.Session, c.At)
	if err != nil {
		return "", 0, err
	}
	if tag.RowsAffected() == 0 { // claimed before: the id written then is the only one there will be
		var have *string
		var state string
		var rounds int
		err := tx.QueryRow(ctx, "SELECT l.session, l.state, COALESCE((SELECT rounds FROM gateway_task_rounds WHERE task_id = $3), 1) "+
			"FROM gateway_trigger_launches l WHERE l.agent = $1 AND l.key = $2", c.Agent, c.Key, c.Task).Scan(&have, &state, &rounds)
		if err != nil {
			return "", 0, err
		}
		if state != "claimed" || have == nil {
			return "", 0, fmt.Errorf("the answers of %s are already decided (%s)", c.Asking, state)
		}
		return *have, rounds, nil
	}
	var round int
	err = tx.QueryRow(ctx, "INSERT INTO gateway_task_rounds (task_id, rounds, updated_at) VALUES ($1, 1, $2) ON CONFLICT (task_id) DO UPDATE "+
		"SET rounds = gateway_task_rounds.rounds + 1, updated_at = EXCLUDED.updated_at WHERE gateway_task_rounds.rounds < $3 RETURNING rounds", c.Task, c.At, c.MaxRounds).Scan(&round)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", 0, nil // the limit: rolled back, and the row with it
	}
	if err != nil {
		return "", 0, err
	}
	raw, err := statusJSON(dispatch.StartStatus{State: dispatch.StartStarting, Session: c.Session}, map[string]any{"round": round, "max_rounds": c.MaxRounds})
	if err != nil {
		return "", 0, err
	}
	if _, err := tx.Exec(ctx, "UPDATE gateway_human_requests SET "+setStart+" WHERE session = $1 AND "+undecided, c.Asking, raw); err != nil {
		return "", 0, err
	}
	return c.Session, round, tx.Commit(ctx)
}

// Waiting is AnswerStore.Waiting.
func (i *Inbox) Waiting(ctx context.Context, session string, s dispatch.StartStatus) error {
	raw, err := statusJSON(s, nil)
	if err != nil {
		return err
	}
	_, err = i.st.Pool.Exec(ctx, "UPDATE gateway_human_requests SET "+setStart+" WHERE session = $1 AND status = 'answered' AND "+undecided, session, raw)
	return err
}

// Decide is AnswerStore.Decide.
func (i *Inbox) Decide(ctx context.Context, d dispatch.StartDecision) error {
	raw, err := statusJSON(d.StartStatus, nil)
	if err != nil {
		return err
	}
	tx, err := i.st.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	tag, err := tx.Exec(ctx, "UPDATE gateway_human_requests SET "+setStart+" WHERE session = $1 AND "+undecided, d.Asking, raw)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	// The row keeps the claimed session when the decision names none, so the ledger still says which id was spent.
	if _, err := tx.Exec(ctx, "INSERT INTO gateway_trigger_launches (agent, key, via, state, session, run, claimed_at) VALUES ($1, $2, 'answer', $3, $4, $5, $6) "+
		"ON CONFLICT (agent, key) DO UPDATE SET state = EXCLUDED.state, session = COALESCE(EXCLUDED.session, gateway_trigger_launches.session), run = EXCLUDED.run, updated_at = now()",
		d.Agent, d.Key, d.Ledger, nullable(d.Session), nullable(d.Run), d.At); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Close is AnswerStore.Close.
func (i *Inbox) Close(ctx context.Context, session string, s dispatch.StartStatus) error {
	raw, err := statusJSON(s, nil)
	if err != nil {
		return err
	}
	_, err = i.st.Pool.Exec(ctx, "UPDATE gateway_human_requests SET status = 'closed', record = jsonb_set(record, '{start}', "+newStart+") || '{\"status\": \"closed\"}'::jsonb, "+
		"updated_at = now() WHERE session = $1 AND status = 'pending' AND "+undecided, session, raw)
	return err
}

// Session is AnswerStore.Session.
func (i *Inbox) Session(ctx context.Context, id string) (*session.Session, error) {
	var raw []byte
	err := i.st.Pool.QueryRow(ctx, "SELECT record FROM gateway_sessions WHERE id = $1", id).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r session.Record
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	return session.FromRecord(r)
}
