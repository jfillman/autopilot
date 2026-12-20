package dispatch_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jfillman/autopilot/gateway/internal/dispatch"
)

// fakePreflightStore is a dispatch.PreflightStore in memory that can be made to fail.
type fakePreflightStore struct {
	mu      sync.Mutex
	rows    map[[2]string]dispatch.PreflightRow
	failGet error
	failPut error
	gets    int
}

func (f *fakePreflightStore) PutPreflight(_ context.Context, agent, fp string, row dispatch.PreflightRow, _ time.Time) (*dispatch.PreflightRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failPut != nil {
		return nil, f.failPut
	}
	if f.rows == nil {
		f.rows = map[[2]string]dispatch.PreflightRow{}
	}
	f.rows[[2]string{agent, fp}] = row
	return &row, nil
}

func (f *fakePreflightStore) GetPreflight(_ context.Context, agent, fp string) (*dispatch.PreflightRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gets++
	if f.failGet != nil {
		return nil, f.failGet
	}
	if r, ok := f.rows[[2]string{agent, fp}]; ok {
		return &r, nil
	}
	return nil, nil
}

// I-127: a run's records carry its definition's Preflight result from the ledger's store. A recorded pass and a recorded fail are
// stamped with their case count; a definition with no result, and one whose result cannot be read, are not-run, and the run goes on.
func TestRunRecordsCarryTheDefinitionsPreflightResultFromTheStore(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		put     *dispatch.PreflightRow
		failGet error
		want    string
		cases   any
	}{
		"a recorded pass":  {&dispatch.PreflightRow{Result: "pass", Cases: 2}, nil, "pass", int64(2)},
		"a recorded fail":  {&dispatch.PreflightRow{Result: "fail", Cases: 1}, nil, "fail", int64(1)},
		"no result":        {nil, nil, "not-run", nil},
		"a lookup failure": {&dispatch.PreflightRow{Result: "pass", Cases: 2}, errors.New("connection refused"), "not-run", nil},
	} {
		t.Run(name, func(t *testing.T) {
			r := launchRig(t, "researcher", nil)
			store := &fakePreflightStore{}
			ledger := &dispatch.PreflightLedger{Store: store}
			r.g.PreflightLedger = ledger
			r.g.Preflight = ledger.Of
			if c.put != nil {
				out := ledger.Put("researcher", dispatch.Fingerprint(r.g.Defs["researcher"]), c.put.Result == "pass", c.put.Cases)
				if out["error"] != nil {
					t.Fatal(out)
				}
			}
			store.failGet = c.failGet
			res, err := r.g.Launch(ctx, "s-0000a1", map[string]any{"prompt": "hi"})
			if err != nil || !res.OK {
				t.Fatalf("the run did not start: %v %v", res, err)
			}
			seen := 0
			for _, rec := range r.records() {
				if rec["kind"] != "run.launch" {
					continue
				}
				seen++
				pf, _ := rec["preflight"].(map[string]any)
				if pf["result"] != c.want || pf["definition"] != "researcher" || fmt.Sprint(pf["cases"]) != fmt.Sprint(c.cases) {
					t.Errorf("preflight %v, want %s with cases %v", pf, c.want, c.cases)
				}
			}
			if seen != 1 || store.gets == 0 {
				t.Fatalf("run.launch records %d, store reads %d: %v", seen, store.gets, r.records())
			}
		})
	}
}

// A score of another fingerprint (a PR's candidate) is kept beside the live definition's and does not replace it; an edited
// definition has no result; a store that cannot keep a score says so in the answer and leaves the definition not-run.
func TestTheLedgerKeepsResultsPerFingerprint(t *testing.T) {
	r := launchRig(t, "researcher", nil)
	live := r.g.Defs["researcher"]
	for _, ledger := range []*dispatch.PreflightLedger{{}, {Store: &fakePreflightStore{}}} {
		ledger.Put("researcher", dispatch.Fingerprint(live), true, 1)
		edited := *live
		edited.Description += " (edited)"
		ledger.Put("researcher", dispatch.Fingerprint(&edited), false, 1)
		if got := ledger.Of(live); got == nil || got.Result != "pass" {
			t.Fatalf("the live definition's result was replaced by a candidate's: %+v", got)
		}
		if got := ledger.Of(&edited); got == nil || got.Result != "fail" {
			t.Fatalf("the candidate's result: %+v", got)
		}
		again := edited
		again.Description += " again"
		if ledger.Of(&again) != nil || ledger.Of(nil) != nil {
			t.Fatal("an unscored definition has a result")
		}
	}
	broken := &dispatch.PreflightLedger{Store: &fakePreflightStore{failPut: errors.New("disk full")}}
	if out := broken.Put("researcher", dispatch.Fingerprint(live), true, 1); out["error"] == nil {
		t.Fatalf("a score the store did not keep was answered as kept: %v", out)
	}
	if broken.Of(live) != nil {
		t.Fatal("a score the store did not keep is stamped")
	}
}
