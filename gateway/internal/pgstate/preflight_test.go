package pgstate_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jfillman/autopilot/gateway/internal/definitions"
	"github.com/jfillman/autopilot/gateway/internal/dispatch"
	"github.com/jfillman/autopilot/gateway/internal/pgstate"
)

// I-127: a definition's Preflight result outlives a gateway restart. A score kept through one gateway's ledger is read by a new one over the
// same database; an older score does not replace a newer one; another fingerprint is another row; a closed store is not-run.
func TestThePreflightLedgerSurvivesARestart(t *testing.T) {
	dsn := scratch(t)
	ctx := context.Background()
	st, err := pgstate.Open(ctx, dsn, 3)
	if err != nil {
		t.Fatal(err)
	}
	live := &definitions.Definition{Name: "researcher", Kind: "task", IdentityType: "delegated", Description: "reads"}
	t0 := time.Now().UTC()
	ledger := &dispatch.PreflightLedger{Store: pgstate.NewPreflightResults(st), Now: func() time.Time { return t0 }}
	if ledger.Of(live) != nil {
		t.Fatal("a new database has a result")
	}
	if out := ledger.Put("researcher", dispatch.Fingerprint(live), true, 2); out["error"] != nil {
		t.Fatal(out)
	}
	older := &dispatch.PreflightLedger{Store: pgstate.NewPreflightResults(st), Now: func() time.Time { return t0.Add(-time.Hour) }}
	// scored before the kept one: changes nothing, and the answer says what is kept
	if out := older.Put("researcher", dispatch.Fingerprint(live), false, 1); out["superseded"] != true || out["result"] != "pass" || out["cases"] != 2 || out["error"] != nil {
		t.Fatalf("an older score's answer: %v", out)
	}
	st.Close(ctx)

	st, err = pgstate.Open(ctx, dsn, 3) // restart
	if err != nil {
		t.Fatal(err)
	}
	ledger = &dispatch.PreflightLedger{Store: pgstate.NewPreflightResults(st), Now: func() time.Time { return t0.Add(time.Minute) }}
	got := ledger.Of(live)
	if got == nil || got.Result != "pass" || got.Cases == nil || *got.Cases != 2 {
		t.Fatalf("after a restart: %+v", got)
	}
	edited := *live
	edited.Description = "reads more"
	if ledger.Of(&edited) != nil {
		t.Fatal("an edited definition has the result of the one that was scored")
	}
	ledger.Put("researcher", dispatch.Fingerprint(&edited), false, 1)
	if got := ledger.Of(&edited); got == nil || got.Result != "fail" {
		t.Fatalf("the edited definition's own score: %+v", got)
	}
	if got := ledger.Of(live); got == nil || got.Result != "pass" {
		t.Fatalf("another fingerprint's score replaced this one: %+v", got)
	}
	ledger.Now = func() time.Time { return t0.Add(2 * time.Minute) }
	if out := ledger.Put("researcher", dispatch.Fingerprint(live), false, 2); out["superseded"] != nil || out["result"] != "fail" { // a later score replaces it
		t.Fatalf("a later score's answer: %v", out)
	}
	if got := ledger.Of(live); got == nil || got.Result != "fail" {
		t.Fatalf("a later score: %+v", got)
	}
	st.Close(ctx)
	if ledger.Of(live) != nil { // the pool is closed: a lookup failure is not-run
		t.Fatal("a store that cannot be read gave a result")
	}
}

// A database migrated by a release before the ledger (no gateway_preflight_results) gets the table from `migrate`, idempotently.
func TestMigrateAddsThePreflightTableToAnOlderDatabase(t *testing.T) {
	dsn := scratch(t)
	ctx := context.Background()
	st, err := pgstate.Open(ctx, dsn, 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool.Exec(ctx, "DROP TABLE gateway_preflight_results"); err != nil {
		t.Fatal(err)
	}
	st.Close(ctx)
	for i := 0; i < 2; i++ {
		if _, err := pgstate.Migrate(ctx, dsn, pgstate.MigrateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var have bool
	if err := conn.QueryRow(ctx, "SELECT to_regclass('gateway_preflight_results') IS NOT NULL").Scan(&have); err != nil || !have {
		t.Fatalf("the table is missing after migrate: %v %v", have, err)
	}
}

// #154 item 1: an agent keeps its latest N rows by scored time; the row just written or answered survives even when it is the oldest;
// another agent's rows are not touched; a row replaced in place does not grow the count.
func TestThePreflightLedgerKeepsTheLatestRowsPerAgent(t *testing.T) {
	dsn := scratch(t)
	ctx := context.Background()
	st, err := pgstate.Open(ctx, dsn, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(ctx)
	store := pgstate.NewPreflightResults(st).WithKeep(3)
	t0 := time.Now().UTC().Truncate(time.Second)
	put := func(agent, fp string, at time.Time) {
		t.Helper()
		row, err := store.PutPreflight(ctx, agent, fp, dispatch.PreflightRow{Result: "pass", Cases: 1}, at)
		if err != nil || row == nil {
			t.Fatalf("put %s/%s: %v", agent, fp, err)
		}
	}
	has := func(agent, fp string) bool {
		t.Helper()
		row, err := store.GetPreflight(ctx, agent, fp)
		if err != nil {
			t.Fatal(err)
		}
		return row != nil
	}
	put("other", "o1", t0.Add(-time.Hour))
	for i, fp := range []string{"f1", "f2", "f3", "f4", "f5"} {
		put("researcher", fp, t0.Add(time.Duration(i)*time.Minute))
	}
	for fp, want := range map[string]bool{"f1": false, "f2": false, "f3": true, "f4": true, "f5": true} {
		if has("researcher", fp) != want {
			t.Fatalf("researcher/%s kept = %v, want %v", fp, !want, want)
		}
	}
	if !has("other", "o1") {
		t.Fatal("another agent's row was pruned")
	}
	// re-scoring a kept fingerprint replaces its row and prunes nothing
	put("researcher", "f3", t0.Add(10*time.Minute))
	if !has("researcher", "f4") || !has("researcher", "f5") || !has("researcher", "f3") {
		t.Fatal("a re-score pruned a kept row")
	}
	// a score older than every kept row: its own row survives (the lookup it answers needs it) and the oldest other row goes
	put("researcher", "old", t0.Add(-24*time.Hour))
	if !has("researcher", "old") || has("researcher", "f4") || !has("researcher", "f3") || !has("researcher", "f5") {
		t.Fatal("an old score: its own row must survive and the oldest other row (f4) go")
	}
}
