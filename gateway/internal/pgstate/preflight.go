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

// PutPreflight keeps a result; one scored earlier than the result kept changes nothing.
func (p *PreflightResults) PutPreflight(ctx context.Context, agent, fingerprint string, row dispatch.PreflightRow, at time.Time) error {
	_, err := p.st.Pool.Exec(ctx, `INSERT INTO gateway_preflight_results (agent, fingerprint, result, cases, scored_at) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (agent, fingerprint) DO UPDATE SET result = EXCLUDED.result, cases = EXCLUDED.cases, scored_at = EXCLUDED.scored_at
		WHERE gateway_preflight_results.scored_at <= EXCLUDED.scored_at`, agent, fingerprint, row.Result, row.Cases, at)
	return err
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
