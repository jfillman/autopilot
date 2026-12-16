package pgstate_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jfillman/autopilot/gateway/internal/pgstate"
)

// before is a database as the release before the answer trigger left it: no counter table, a ledger that does not know `answer`, and rows.
func before(t *testing.T, ctx context.Context, dsn string) {
	t.Helper()
	if _, err := pgstate.Migrate(ctx, dsn, pgstate.MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	for _, q := range []string{"DROP TABLE gateway_task_rounds",
		"ALTER TABLE gateway_trigger_launches DROP CONSTRAINT gateway_trigger_launches_via_check, ADD CONSTRAINT gateway_trigger_launches_via_check CHECK (via IN ('stream', 'recent', 'reconcile', 'schedule', 'rabbitmq'))",
		"INSERT INTO gateway_trigger_launches (agent, key, via, state, claimed_at) VALUES ('a', 'k', 'stream', 'launched', now())",
		`INSERT INTO gateway_human_requests (id, session, status, expires_at, record) VALUES ('h-000000000001', 's-1', 'pending', now() + interval '1 hour',
			'{"id":"h-000000000001","session":"s-1","status":"pending","created_at":"2026-12-01T00:00:00+00:00","expires_at":"2099-12-01T00:00:00+00:00","question":"go?","owner":"user:a","extra":{}}')`} {
		if _, err := c.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
}

// Both ways a database is brought up (migrate, and serve's own start) take the previous release's: the rows stay as they were, the ledger
// takes `answer`, and what another release would write is still taken. A second run replaces nothing.
func TestAnOlderDatabaseGetsWhatTheAnswerTriggerNeeds(t *testing.T) {
	ctx := context.Background()
	for name, up := range map[string]func(dsn string) error{
		"migrate": func(dsn string) error { _, err := pgstate.Migrate(ctx, dsn, pgstate.MigrateOptions{}); return err },
		"serve": func(dsn string) error {
			st, err := pgstate.Open(ctx, dsn, 2)
			if err == nil {
				st.Close(ctx)
			}
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			dsn := scratch(t)
			before(t, ctx, dsn)
			c, err := pgx.Connect(ctx, dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close(ctx)
			rows := func() (s string) {
				if err := c.QueryRow(ctx, "SELECT (SELECT string_agg(l::text, ';') FROM gateway_trigger_launches l) || (SELECT string_agg(h::text, ';') FROM gateway_human_requests h)").Scan(&s); err != nil {
					t.Fatal(err)
				}
				return s
			}
			constraint := func() (oid uint32) {
				if err := c.QueryRow(ctx, "SELECT oid FROM pg_constraint WHERE conname = 'gateway_trigger_launches_via_check'").Scan(&oid); err != nil {
					t.Fatal(err)
				}
				return oid
			}
			was := rows()
			if err := up(dsn); err != nil {
				t.Fatal(err)
			}
			if rows() != was {
				t.Fatal("an existing row changed")
			}
			first := constraint()
			if err := up(dsn); err != nil || constraint() != first {
				t.Fatalf("a second run replaced the constraint (%v)", err)
			}
			for _, via := range []string{"answer", "stream", "rabbitmq"} {
				if _, err := c.Exec(ctx, "INSERT INTO gateway_trigger_launches (agent, key, via, state, claimed_at) VALUES ('a', $1, $1, 'claimed', $2)", via, time.Now()); err != nil {
					t.Errorf("%s: %v", via, err)
				}
			}
			if _, err := c.Exec(ctx, "INSERT INTO gateway_trigger_launches (agent, key, via, state, claimed_at) VALUES ('a', 'x', 'guess', 'claimed', now())"); err == nil || !strings.Contains(err.Error(), "via_check") {
				t.Errorf("an unknown via: %v", err)
			}
			st, err := pgstate.Open(ctx, dsn, 2)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close(ctx)
			r, err := pgstate.NewInbox(st).Get(ctx, "h-000000000001")
			if err != nil || r == nil || r.Start != nil {
				t.Fatalf("a question asked before the upgrade: %+v %v", r, err)
			}
			if ids, err := pgstate.NewInbox(st).Unstarted(ctx, time.Now()); err != nil || len(ids) != 0 {
				t.Fatalf("a question asked before the upgrade is due: %v %v", ids, err)
			}
		})
	}
}
