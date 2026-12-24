package pgstate

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jfillman/autopilot/gateway/internal/dispatch"
)

// PreflightResults is dispatch.PreflightStore on gateway_preflight_results: the latest Preflight result of each scored definition,
// by agent name and the definition's fingerprint.
type PreflightResults struct {
	st *State
	// keep is how many rows of one agent are kept, the latest by scored_at (DefaultPreflightKeep when built by NewPreflightResults).
	keep int
}

// DefaultPreflightKeep is the number of rows kept per agent when nothing sets it (PREFLIGHT_KEEP_PER_AGENT).
const DefaultPreflightKeep = 50

// NewPreflightResults returns the Preflight ledger's store on st, keeping the latest DefaultPreflightKeep rows of each agent.
func NewPreflightResults(st *State) *PreflightResults {
	return &PreflightResults{st: st, keep: DefaultPreflightKeep}
}

// WithKeep sets how many rows of one agent are kept; n must be at least 1 (a smaller n is ignored: the ledger never keeps nothing).
func (p *PreflightResults) WithKeep(n int) *PreflightResults {
	if n >= 1 {
		p.keep = n
	}
	return p
}

var _ dispatch.PreflightStore = (*PreflightResults)(nil)

// PutPreflight keeps a result and answers the row kept: one scored earlier than the result kept changes nothing, and the answer is the
// kept row. The upsert's RETURNING gives the written row, and when the guard refused the write the kept row is read in the same
// snapshot. The row of this fingerprint holds one of the `keep` slots; the agent's other rows beyond the latest `keep-1` (by scored_at, then fingerprint) are deleted in the same transaction, never the row
// of this (agent, fingerprint): the result just kept or answered is always there, and so is every other agent's.
func (p *PreflightResults) PutPreflight(ctx context.Context, agent, fingerprint string, row dispatch.PreflightRow, at time.Time) (*dispatch.PreflightRow, error) {
	var kept dispatch.PreflightRow
	tx, err := p.st.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // a no-op after Commit
	// One writer per agent at a time, so two scores of different fingerprints cannot each prune before the other commits (READ COMMITTED
	// would let both leave the agent over its keep).
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('gateway_preflight_results/' || $1, 0))`, agent); err != nil {
		return nil, err
	}
	err = tx.QueryRow(ctx, `WITH up AS (
		INSERT INTO gateway_preflight_results (agent, fingerprint, result, cases, scored_at) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (agent, fingerprint) DO UPDATE SET result = EXCLUDED.result, cases = EXCLUDED.cases, scored_at = EXCLUDED.scored_at
		WHERE gateway_preflight_results.scored_at <= EXCLUDED.scored_at
		RETURNING result, cases)
		SELECT result, cases FROM up
		UNION ALL
		SELECT result, cases FROM gateway_preflight_results WHERE agent = $1 AND fingerprint = $2 AND NOT EXISTS (SELECT 1 FROM up)`,
		agent, fingerprint, row.Result, row.Cases, at).Scan(&kept.Result, &kept.Cases)
	if err != nil {
		return nil, err
	}
	keep := p.keep
	if keep < 1 {
		keep = DefaultPreflightKeep
	}
	if _, err := tx.Exec(ctx, `DELETE FROM gateway_preflight_results d WHERE d.agent = $1 AND d.fingerprint <> $2 AND d.fingerprint NOT IN (
		SELECT fingerprint FROM gateway_preflight_results WHERE agent = $1 AND fingerprint <> $2 ORDER BY scored_at DESC, fingerprint DESC LIMIT $3)`,
		agent, fingerprint, keep-1); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &kept, nil
}

// GetPreflight is the result kept for (agent, fingerprint), or nil.
func (p *PreflightResults) GetPreflight(ctx context.Context, agent, fingerprint string) (*dispatch.PreflightRow, error) {
	var row dispatch.PreflightRow
	err := p.st.Pool.QueryRow(ctx, "SELECT result, cases FROM gateway_preflight_results WHERE agent = $1 AND fingerprint = $2",
		agent, fingerprint).Scan(&row.Result, &row.Cases)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}
