package pgstate_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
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

// ledgerRig is a store that keeps `keep` rows per agent on a scratch database.
type ledgerRig struct {
	t     *testing.T
	st    *pgstate.State
	dsn   string
	store *pgstate.PreflightResults
}

func newLedgerRig(t *testing.T, keep int) *ledgerRig {
	t.Helper()
	dsn := scratch(t)
	st, err := pgstate.Open(context.Background(), dsn, 3)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close(context.Background()) })
	return &ledgerRig{t: t, st: st, dsn: dsn, store: pgstate.NewPreflightResults(st).WithKeep(keep)}
}

// score keeps a result and prunes as the gateway does after one: the scored fingerprint and the loaded definition's are protected.
func (r *ledgerRig) score(agent, fp string, at time.Time, loaded ...string) {
	r.t.Helper()
	ctx := context.Background()
	if row, err := r.store.PutPreflight(ctx, agent, fp, dispatch.PreflightRow{Result: "pass", Cases: 1}, at); err != nil || row == nil {
		r.t.Fatalf("put %s/%s: %v", agent, fp, err)
	}
	if err := r.store.PrunePreflight(ctx, agent, append([]string{fp}, loaded...)); err != nil {
		r.t.Fatalf("prune %s: %v", agent, err)
	}
}

func (r *ledgerRig) wantRows(agent string, want ...string) {
	r.t.Helper()
	rows, err := r.st.Pool.Query(context.Background(), "SELECT fingerprint FROM gateway_preflight_results WHERE agent = $1", agent)
	if err != nil {
		r.t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		r.t.Fatal(err)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		r.t.Fatalf("%s keeps %v, want %v", agent, got, want)
	}
}

func (r *ledgerRig) count(agent string) (n int) {
	r.t.Helper()
	if err := r.st.Pool.QueryRow(context.Background(), "SELECT count(*) FROM gateway_preflight_results WHERE agent = $1", agent).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n
}

// #154 item 1: an agent keeps its latest N rows by scored time; the row just written survives even when it is the oldest; another agent's
// rows are not touched; a row replaced in place does not grow the count.
func TestThePreflightLedgerKeepsTheLatestRowsPerAgent(t *testing.T) {
	r := newLedgerRig(t, 3)
	t0 := time.Now().UTC().Truncate(time.Second)
	r.score("other", "o1", t0.Add(-time.Hour))
	for i, fp := range []string{"f1", "f2", "f3", "f4", "f5"} {
		r.score("researcher", fp, t0.Add(time.Duration(i)*time.Minute))
	}
	r.wantRows("researcher", "f3", "f4", "f5")
	r.wantRows("other", "o1")
	// re-scoring a kept fingerprint replaces its row and prunes nothing
	r.score("researcher", "f3", t0.Add(10*time.Minute))
	r.wantRows("researcher", "f3", "f4", "f5")
	// a score older than every kept row: its own row survives and the oldest other row goes
	r.score("researcher", "old", t0.Add(-24*time.Hour))
	r.wantRows("researcher", "f3", "f5", "old")
}

// The loaded definition's row is never pruned, however many candidates are scored after it: its open runs' records read it.
func TestThePreflightLedgerNeverPrunesTheLoadedDefinition(t *testing.T) {
	r := newLedgerRig(t, 3)
	live := &definitions.Definition{Name: "researcher", Kind: "task", IdentityType: "delegated", Description: "reads"}
	fp := dispatch.Fingerprint(live)
	ledger := &dispatch.PreflightLedger{Store: r.store}
	t0 := time.Now().UTC().Truncate(time.Second)
	r.score("researcher", fp, t0, fp)
	for i, c := range []string{"c1", "c2", "c3", "c4", "c5"} {
		r.score("researcher", c, t0.Add(time.Duration(i+1)*time.Minute), fp)
		if got := ledger.Of(live); got == nil || got.Result != "pass" {
			t.Fatalf("after %s the loaded definition reads %+v", c, got)
		}
	}
	r.wantRows("researcher", fp, "c4", "c5") // it holds one of the 3 slots
	// a loaded definition that was never scored takes no slot
	r.score("researcher", "c6", t0.Add(time.Hour), "unscored")
	r.wantRows("researcher", "c4", "c5", "c6")
	// keep 1: the row just written and the loaded definition's both stay
	r.store.WithKeep(1)
	r.score("researcher", "c7", t0.Add(2*time.Hour), "c4")
	r.wantRows("researcher", "c4", "c7")
}

// A backlog above the batch goes a batch per score, oldest first, and no score fails on it.
func TestThePreflightLedgerPrunesABacklogInBatches(t *testing.T) {
	r := newLedgerRig(t, 3)
	backlog := 2*pgstate.PreflightPruneBatch + 10
	t0 := time.Now().UTC().Truncate(time.Second)
	if _, err := r.st.Pool.Exec(context.Background(), `INSERT INTO gateway_preflight_results (agent, fingerprint, result, cases, scored_at)
		SELECT 'researcher', 'b' || i, 'pass', 1, $1::timestamptz + i * interval '1 second' FROM generate_series(1, $2::int) i`,
		t0.Add(-24*time.Hour), backlog); err != nil {
		t.Fatal(err)
	}
	r.score("researcher", "n1", t0)
	if n, want := r.count("researcher"), backlog+1-pgstate.PreflightPruneBatch; n != want {
		t.Fatalf("after one score %d rows, want %d", n, want)
	}
	var oldest int
	if err := r.st.Pool.QueryRow(context.Background(),
		"SELECT min(substr(fingerprint, 2)::int) FROM gateway_preflight_results WHERE agent = 'researcher' AND fingerprint LIKE 'b%'").Scan(&oldest); err != nil {
		t.Fatal(err)
	}
	if want := pgstate.PreflightPruneBatch + 1; oldest != want {
		t.Fatalf("the oldest row left is b%d, want b%d", oldest, want)
	}
	r.score("researcher", "n2", t0.Add(time.Minute))
	r.score("researcher", "n3", t0.Add(2*time.Minute))
	r.wantRows("researcher", "n1", "n2", "n3")
}

// Concurrent scores of one agent leave exactly its keep.
func TestConcurrentScoresLeaveAnAgentAtItsKeep(t *testing.T) {
	r := newLedgerRig(t, 3)
	ctx := context.Background()
	t0 := time.Now().UTC().Truncate(time.Second)
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fp := fmt.Sprintf("f%02d", i)
			if _, err := r.store.PutPreflight(ctx, "researcher", fp, dispatch.PreflightRow{Result: "pass", Cases: 1}, t0.Add(time.Duration(i)*time.Minute)); err != nil {
				t.Errorf("put %s: %v", fp, err)
			}
			if err := r.store.PrunePreflight(ctx, "researcher", []string{fp}); err != nil {
				t.Errorf("prune after %s: %v", fp, err)
			}
		}()
	}
	wg.Wait()
	if n := r.count("researcher"); n != 3 {
		t.Fatalf("%d rows, want 3", n)
	}
}

// A row that is scored again while a prune is deleting it stays: the prune waits for the score and then finds another scored time.
func TestAPruneKeepsARowThatIsScoredAgainMeanwhile(t *testing.T) {
	r := newLedgerRig(t, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t0 := time.Now().UTC().Truncate(time.Second)
	for i, fp := range []string{"a", "b"} {
		if _, err := r.store.PutPreflight(ctx, "researcher", fp, dispatch.PreflightRow{Result: "pass", Cases: 1}, t0.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	conn, err := pgx.Connect(ctx, r.dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "UPDATE gateway_preflight_results SET scored_at = $1 WHERE agent = 'researcher' AND fingerprint = 'a'", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- r.store.PrunePreflight(ctx, "researcher", []string{"b"}) }()
	for waiting := false; !waiting; {
		select {
		case err := <-done:
			t.Fatalf("the prune did not wait for the score: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
		if err := r.st.Pool.QueryRow(ctx,
			"SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock')").Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	r.wantRows("researcher", "a", "b")
}
