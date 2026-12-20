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
type PreflightResults struct{ st *State }

// NewPreflightResults returns the Preflight ledger's store on st.
func NewPreflightResults(st *State) *PreflightResults { return &PreflightResults{st: st} }

var _ dispatch.PreflightStore = (*PreflightResults)(nil)

// PutPreflight keeps a result and answers the row kept: one scored earlier than the result kept changes nothing, and the answer is the
// kept row. One statement: the upsert's RETURNING gives the written row, and when the guard refused the write the kept row is read
// in the same snapshot.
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
