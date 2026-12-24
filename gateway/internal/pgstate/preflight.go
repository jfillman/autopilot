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

// PreflightPruneBatch is how many rows one PrunePreflight deletes at most, so the first score after an upgrade does not delete an agent's
// whole backlog in one statement; each later score takes the next batch.
const PreflightPruneBatch = 500

// PutPreflight keeps a result and answers the row kept: one scored earlier than the result kept changes nothing, and the answer is the
// kept row. One statement: the upsert's RETURNING gives the written row, and when the guard refused the write the kept row is read
// in the same snapshot. It deletes nothing: PrunePreflight does, once the result is committed.
func (p *PreflightResults) PutPreflight(ctx context.Context, agent, fingerprint string, row dispatch.PreflightRow, at time.Time) (*dispatch.PreflightRow, error) {
	var kept dispatch.PreflightRow
	err := p.st.Pool.QueryRow(ctx, `WITH up AS (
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
	return &kept, nil
}

// PrunePreflight deletes the agent's rows beyond `keep`, oldest first and at most PreflightPruneBatch of them. The rows of the protected
// fingerprints are never deleted and take the first of the `keep` slots; the rest go to the latest rows by scored_at, then fingerprint.
// (With more protected rows than slots, all the protected ones stay.) Another agent's rows are not touched.
func (p *PreflightResults) PrunePreflight(ctx context.Context, agent string, protect []string) error {
	keep := p.keep
	if keep < 1 {
		keep = DefaultPreflightKeep
	}
	if protect == nil {
		protect = []string{} // a NULL array would make the comparisons below NULL
	}
	tx, err := p.st.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // a no-op after Commit
	// One prune per agent at a time. The lock is its own statement, so the DELETE's snapshot (READ COMMITTED) is taken once it is held and
	// sees what the prune before it deleted and every score committed until then.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('gateway_preflight_results/' || $1, 0))`, agent); err != nil {
		return err
	}
	// A score does not take the lock, so it can replace a row this statement has already chosen. Matching scored_at as well as the
	// fingerprint keeps that row: the DELETE waits for the score, checks the row again and finds another scored_at.
	if _, err := tx.Exec(ctx, `DELETE FROM gateway_preflight_results d WHERE d.agent = $1 AND (d.fingerprint, d.scored_at) IN (
		SELECT fingerprint, scored_at FROM (
			SELECT fingerprint, scored_at FROM gateway_preflight_results WHERE agent = $1
			ORDER BY (fingerprint = ANY($2::text[])) DESC, scored_at DESC, fingerprint DESC OFFSET $3) beyond
		WHERE fingerprint <> ALL($2::text[]) ORDER BY scored_at, fingerprint LIMIT $4)`,
		agent, protect, keep, PreflightPruneBatch); err != nil {
		return err
	}
	return tx.Commit(ctx)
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
