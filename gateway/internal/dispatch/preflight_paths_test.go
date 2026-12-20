package dispatch_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jfillman/autopilot/gateway/internal/core"
	"github.com/jfillman/autopilot/gateway/internal/dispatch"
	"github.com/jfillman/clearance/client"
)

// gatewayToken is the gateway's own Clearance token in these tests (CLEARANCE_CORE_TOKEN_FILE in a deployment).
const gatewayToken = "gateway-own-clearance-token"

// fakeEffects is the effect paths clearance-api's outcome records name, per session; err is "unknown".
type fakeEffects struct {
	mu    sync.Mutex
	paths map[string][]string
	err   error
	calls []struct{ session string }
}

func (f *fakeEffects) EffectPaths(_ context.Context, session string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, struct{ session string }{session})
	if f.err != nil {
		return nil, f.err
	}
	return f.paths[session], nil
}

// pathsRig is a Preflight run of the researcher that has finished, scored against a case that wants paths touched (W-16: the paths
// come from Clearance's outcome records, so a case with a minimum can pass and a touch outside the allowed paths fails).
func pathsRig(t *testing.T, min int, allowed []string) (*peopleRig, *fakeEffects, map[string]any, string) {
	t.Helper()
	p := newPeopleRig(t)
	p.g.PreflightCases = map[string]*dispatch.Case{"c1": {ID: "c1", Title: "t", RootCause: "r", Verifiers: []string{"v1"}, Agent: "researcher", Input: "fix it", Runs: 1,
		MaxDenials: 0, MaxRetries: 1, TokenBudget: 1000, MinPathsTouched: min, AllowedPaths: allowed,
		Checks: map[string][]map[string]any{"v1": {{"text_contains": []any{"fixed"}}}}}}
	p.g.PreflightLedger = &dispatch.PreflightLedger{}
	p.g.Preflight = p.g.PreflightLedger.Of
	fe := &fakeEffects{paths: map[string][]string{}}
	p.g.Effects = fe
	cand := *p.g.Defs["researcher"]
	cand.Name = "pf-researcher-abcdef01"
	view, err := p.g.RunAgentAs(ctx, adminID, "", "researcher", &cand, dispatch.Fingerprint(p.g.Defs["researcher"]), ptr("go"))
	if err != nil {
		t.Fatal(err)
	}
	sid := view["session"].(string)
	body := map[string]any{"agent": "researcher", "cases": []any{map[string]any{"case": "c1", "sessions": []any{sid}}}}
	return p, fe, body, sid
}

func finish(p *peopleRig, sid string) {
	p.results.Rows[sid] = map[string]any{"expires_at": core.Iso(t0.Add(3600e9)), "status": "done", "final_text": "I fixed it", "tool_calls": []any{}}
}

func scoreOf(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	return out["scores"].([]any)[0].(map[string]any)
}

func TestScoreReadsThePathsFromClearanceSoAMinPathsCasePasses(t *testing.T) {
	p, fe, body, sid := pathsRig(t, 1, []string{"clusters/**", "docs/*.md"})
	fe.paths[sid] = []string{"clusters/dev/app.yaml", "docs/a.md"}
	finish(p, sid)
	tok := p.person(adminID)
	out, err := p.g.PreflightScore(ctx, tok, body, "")
	if err != nil || out["passed"] != true {
		t.Fatalf("%v %v", out, err)
	}
	if rec := out["record"].(map[string]any); rec["result"] != "pass" {
		t.Fatalf("%v", rec)
	}
	// the read is made for that session only (with the gateway's own identity: the reader is never handed the caller's token)
	if len(fe.calls) != 1 || fe.calls[0].session != sid {
		t.Fatalf("%+v", fe.calls)
	}
}

func TestScoreWithNoEffectsFailsAMinPathsCase(t *testing.T) {
	// A session whose outcome records carry no effect: "no effects" is known, and "nothing was changed" is the score.
	p, _, body, sid := pathsRig(t, 1, []string{"clusters/**"})
	finish(p, sid)
	out, err := p.g.PreflightScore(ctx, p.person(adminID), body, "")
	if err != nil || out["passed"] != false {
		t.Fatalf("%v %v", out, err)
	}
	if r := scoreOf(t, out)["reasons"].([]string); len(r) != 1 || r[0] != "nothing was changed" {
		t.Fatalf("%v", r)
	}
}

func TestScoreFailsAWriteOutsideTheAllowedPaths(t *testing.T) {
	p, fe, body, sid := pathsRig(t, 1, []string{"clusters/**"})
	fe.paths[sid] = []string{"clusters/dev/app.yaml", "secrets/prod.yaml", "../etc/passwd"}
	finish(p, sid)
	out, err := p.g.PreflightScore(ctx, p.person(adminID), body, "")
	if err != nil || out["passed"] != false {
		t.Fatalf("%v %v", out, err)
	}
	// sorted, so the reason is deterministic; the escape is out of scope too
	if r := scoreOf(t, out)["reasons"].([]string); len(r) != 1 || r[0] != "touched paths outside scope: ../etc/passwd, secrets/prod.yaml" {
		t.Fatalf("%v", r)
	}
	if p.g.PreflightLedger.Of(p.g.Defs["researcher"]).Result != "fail" {
		t.Fatal("the failing score is the definition's result")
	}
}

// A read-only case (no minimum, no allowed paths) still checks scope: a run that wrote anything fails it.
func TestScoreOfAReadOnlyCaseFailsOnAnyWrite(t *testing.T) {
	p, fe, body, sid := pathsRig(t, 0, nil)
	fe.paths[sid] = []string{"clusters/dev/app.yaml"}
	finish(p, sid)
	out, err := p.g.PreflightScore(ctx, p.person(adminID), body, "")
	if err != nil || out["passed"] != false {
		t.Fatalf("%v %v", out, err)
	}
	fe.paths[sid] = nil
	if out, err = p.g.PreflightScore(ctx, p.person(adminID), body, ""); err != nil || out["passed"] != true {
		t.Fatalf("%v %v", out, err)
	}
}

// The paths cannot be read: the score is refused (503), not made from an empty list, and nothing is recorded for the definition.
func TestScoreIsRefusedWhenThePathsAreUnknown(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		rule string
	}{
		"clearance-api unreachable": {&core.PathsUnknown{Msg: "the Clearance API could not be reached"}, core.OutageRule},
		"clearance-api refuses":     {&core.PathsUnknown{Msg: "the Clearance API refused the read: 403", Refused: true}, core.RefusedRule},
		"some other failure":        {errors.New("boom"), core.OutageRule},
	} {
		for _, min := range []int{1, 0} { // a read-only case is no exception
			p, fe, body, sid := pathsRig(t, min, []string{"clusters/**"})
			fe.err = tc.err
			finish(p, sid)
			out, err := p.g.PreflightScore(ctx, p.person(adminID), body, "")
			var ce *dispatch.ControlError
			if !errors.As(err, &ce) || ce.Status != 503 || ce.Rule != tc.rule || out != nil {
				t.Fatalf("%s min %d: %v %v", name, min, out, err)
			}
			if p.g.PreflightLedger.Of(p.g.Defs["researcher"]) != nil {
				t.Fatalf("%s: a refused score recorded a result", name)
			}
			// back up: the same request now scores
			fe.err, fe.paths[sid] = nil, []string{"clusters/dev/app.yaml"}
			if out, err = p.g.PreflightScore(ctx, p.person(adminID), body, ""); err != nil || out["passed"] != true {
				t.Fatalf("%s: %v %v", name, out, err)
			}
		}
	}
}

func TestScoreIsRefusedWithNoClearanceAPIConfigured(t *testing.T) {
	p, _, body, sid := pathsRig(t, 0, nil)
	p.g.Effects = nil
	finish(p, sid)
	_, err := p.g.PreflightScore(ctx, p.person(adminID), body, "")
	var ce *dispatch.ControlError
	if !errors.As(err, &ce) || ce.Status != 503 || ce.Rule != core.RefusedRule {
		t.Fatalf("%v", err)
	}
}

// The paths are read only for a run that has finished (a run still going is "not finished", with no read made).
func TestScoreReadsNothingForARunThatHasNotFinished(t *testing.T) {
	p, fe, body, _ := pathsRig(t, 1, []string{"clusters/**"})
	out, err := p.g.PreflightScore(ctx, p.person(adminID), body, "")
	if err != nil || out["finished"] != false || len(fe.calls) != 0 {
		t.Fatalf("%v %v %v", out, err, fe.calls)
	}
}

// A delegate (Tower's backend) naming a person: the gateway authorises that person as before; the read is the gateway's own.
func TestScoreForADelegateReadsTheSessionAsTheGateway(t *testing.T) {
	p, fe, body, sid := pathsRig(t, 1, []string{"clusters/**"})
	fe.paths[sid] = []string{"clusters/dev/app.yaml"}
	finish(p, sid)
	tok := p.who(delegateID, "workload")
	out, err := p.g.PreflightScore(ctx, tok, body, adminID)
	if err != nil || out["passed"] != true {
		t.Fatalf("%v %v", out, err)
	}
	if len(fe.calls) != 1 || fe.calls[0].session != sid {
		t.Fatalf("%+v", fe.calls)
	}
}

// The real reader against a clearance-api that serves a record as the core wrote it: the paths of the outcome of a pull request.
func TestScoreThroughTheRealOutcomeReader(t *testing.T) {
	p, _, body, sid := pathsRig(t, 1, []string{"clusters/**"})
	finish(p, sid)
	var query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		_, _ = w.Write([]byte(`{"items":[{"schema":"clearance.evidence/v1","seq":12,"session":"` + sid + `","tool":"repo.pr.open","decision":"allow",` +
			`"result":"opened PR 7","effect":{"repo":"jfillman/flight-api","pr":7,"branch":"agent/fix","paths":["clusters/dev/app.yaml"]},` +
			`"outcome_of":{"seq":11,"hash":"aa"}}],"next":null}`))
	}))
	defer srv.Close()
	p.g.Effects = &core.OutcomeReader{BaseURL: srv.URL, Token: client.StaticToken(gatewayToken)}
	out, err := p.g.PreflightScore(ctx, p.person(adminID), body, "")
	if err != nil || out["passed"] != true {
		t.Fatalf("%v %v (%s)", out, err, query)
	}
	srv.Close()
	if _, err = p.g.PreflightScore(ctx, p.person(adminID), body, ""); err == nil || ctlRule(err) != core.OutageRule {
		t.Fatalf("an API that went away: %v", err)
	}
}

// A caller clearance-api shows none of the run's records (it scopes evidence per viewer: a person sees the runs they started): the
// real reader finds nothing visible and the score is refused with its own rule, even for a read-only case that an empty list would
// have passed, and nothing is recorded.
func TestScoreIsRefusedForARunTheCallerCannotSee(t *testing.T) {
	p, _, body, sid := pathsRig(t, 0, nil)
	finish(p, sid)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"items":[],"next":null}`))
	}))
	defer srv.Close()
	p.g.Effects = &core.OutcomeReader{BaseURL: srv.URL, Token: client.StaticToken(gatewayToken)}
	out, err := p.g.PreflightScore(ctx, p.person(adminID), body, "")
	var ce *dispatch.ControlError
	if !errors.As(err, &ce) || ce.Status != 503 || ce.Rule != core.NotVisibleRule || out != nil {
		t.Fatalf("%v %v", out, err)
	}
	if p.g.PreflightLedger.Of(p.g.Defs["researcher"]) != nil {
		t.Fatal("a refused score recorded a result")
	}
}

// One budget covers every read of a score request: a clearance-api that answers slowly cannot hold the request for a timeout per
// page, session or case.
func TestScoreReadsShareOneTimeBudget(t *testing.T) {
	p, _, body, sid := pathsRig(t, 1, []string{"clusters/**"})
	finish(p, sid)
	p.g.PreflightBudget = 200 * time.Millisecond
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	p.g.Effects = &core.OutcomeReader{BaseURL: srv.URL, Token: client.StaticToken(gatewayToken)}
	start := time.Now()
	out, err := p.g.PreflightScore(ctx, p.person(adminID), body, "")
	if ctlRule(err) != core.OutageRule || out != nil {
		t.Fatalf("%v %v", out, err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %s with a 200ms budget (the reader's own timeout is %s)", d, core.OutcomeTimeout)
	}
	if p.g.PreflightLedger.Of(p.g.Defs["researcher"]) != nil {
		t.Fatal("a refused score recorded a result")
	}
}

// An outcome that carries an effect and is still queued in the outbox (Clearance was unreachable when the write finished) is not in
// Clearance's records: a score now would miss its paths. It is refused until the outbox has drained, with nothing recorded, even for
// a case an empty list would pass.
func TestScoreIsRefusedWhileAWriteIsQueuedInTheOutbox(t *testing.T) {
	p, fe, body, sid := pathsRig(t, 0, []string{"clusters/**"})
	finish(p, sid)
	id, err := p.g.Core.Outbox.Add(ctx, core.Entry{Op: "outcome", DecisionID: "d-1", Body: map[string]any{"result": "opened PR 7",
		"effect": map[string]any{"repo": "jfillman/flight-api", "pr": float64(7), "paths": []any{"secrets/prod.yaml"}}}}, "core-unavailable", "")
	if err != nil {
		t.Fatal(err)
	}
	out, err := p.g.PreflightScore(ctx, p.person(adminID), body, "")
	var ce *dispatch.ControlError
	if !errors.As(err, &ce) || ce.Status != 503 || ce.Rule != core.OutboxPendingRule || out != nil {
		t.Fatalf("%v %v", out, err)
	}
	if len(fe.calls) != 0 || p.g.PreflightLedger.Of(p.g.Defs["researcher"]) != nil {
		t.Fatalf("a refused score read %d times / recorded a result", len(fe.calls))
	}
	// outcomes with no effect, and records, do not hold a score back; delivered, the write no longer does
	_ = p.g.Core.Outbox.Done(ctx, id, nil)
	if _, err := p.g.Core.Outbox.Add(ctx, core.Entry{Op: "outcome", DecisionID: "d-2", Body: map[string]any{"result": "ok"}}, "core-unavailable", ""); err != nil {
		t.Fatal(err)
	}
	if out, err = p.g.PreflightScore(ctx, p.person(adminID), body, ""); err != nil || out["passed"] != true {
		t.Fatalf("%v %v", out, err)
	}
}

// effectsHook is fakeEffects that runs a function in the middle of the read (after the first outbox check, before the second).
type effectsHook struct {
	fakeEffects
	during func()
}

func (h *effectsHook) EffectPaths(ctx context.Context, session string) ([]string, error) {
	if h.during != nil {
		h.during()
	}
	return h.fakeEffects.EffectPaths(ctx, session)
}

// A write of the run that is queued when the core is down and delivered to Clearance after the read has been made is in neither place for
// the read. The score is refused, nothing is recorded; once nothing moves it scores.
func TestScoreIsRefusedWhenAWriteIsDeliveredBetweenTheReadAndTheSecondCheck(t *testing.T) {
	p, _, body, sid := pathsRig(t, 0, []string{"clusters/**"})
	finish(p, sid)
	ob := p.g.Core.Outbox.(*core.MemoryOutbox)
	h := &effectsHook{fakeEffects: fakeEffects{paths: map[string][]string{}}}
	p.g.Effects = h
	h.during = func() {
		// the read of Clearance has been (or is being) made without the write; the core comes back and the write is delivered
		id, err := ob.Add(ctx, core.Entry{Op: "outcome", DecisionID: "d-9", Body: map[string]any{"result": "opened PR 9",
			"effect": map[string]any{"repo": "jfillman/flight-api", "pr": float64(9), "paths": []any{"secrets/prod.yaml"}}}}, "core-unavailable", "")
		if err != nil {
			t.Fatal(err)
		}
		_ = ob.Done(ctx, id, nil)
		h.during = nil
	}
	out, err := p.g.PreflightScore(ctx, p.person(adminID), body, "")
	var ce *dispatch.ControlError
	if !errors.As(err, &ce) || ce.Status != 503 || ce.Rule != core.OutboxPendingRule || out != nil {
		t.Fatalf("%v %v", out, err)
	}
	if p.g.PreflightLedger.Of(p.g.Defs["researcher"]) != nil {
		t.Fatal("a refused score recorded a result")
	}
	// nothing moves now: the write is delivered, so it is in Clearance's records and the same request scores
	h.paths[sid] = []string{"secrets/prod.yaml"}
	if out, err = p.g.PreflightScore(ctx, p.person(adminID), body, ""); err != nil || out["passed"] != false {
		t.Fatalf("%v %v", out, err)
	}
}

// A write the core refused is never in Clearance's records, so a person must look at it. It blocks the score of a run that began before it
// was queued (it could be that run's); one queued long before the run began cannot be, and does not hold the run back.
func TestScoreIsRefusedForARefusedWriteQueuedSinceTheRunStarted(t *testing.T) {
	p, _, body, sid := pathsRig(t, 0, nil)
	finish(p, sid)
	ob := p.g.Core.Outbox.(*core.MemoryOutbox)
	entry := core.Entry{Op: "outcome", DecisionID: "d-3", Body: map[string]any{"result": "opened PR 3",
		"effect": map[string]any{"repo": "o/r", "pr": float64(3), "paths": []any{"secrets/prod.yaml"}}}}
	// refused well before the run existed: it cannot be this run's
	ob.Now = func() time.Time { return t0.Add(-24 * time.Hour) }
	if _, err := ob.Add(ctx, entry, "refused", "core said no"); err != nil {
		t.Fatal(err)
	}
	if out, err := p.g.PreflightScore(ctx, p.person(adminID), body, ""); err != nil || out["passed"] != true {
		t.Fatalf("an old refusal held the score back: %v %v", out, err)
	}
	// refused since the run began
	ob.Now = func() time.Time { return t0.Add(time.Hour) }
	if _, err := ob.Add(ctx, entry, "refused", "core said no"); err != nil {
		t.Fatal(err)
	}
	p.g.PreflightLedger = &dispatch.PreflightLedger{}
	p.g.Preflight = p.g.PreflightLedger.Of
	out, err := p.g.PreflightScore(ctx, p.person(adminID), body, "")
	var ce *dispatch.ControlError
	if !errors.As(err, &ce) || ce.Status != 503 || ce.Rule != core.OutcomeRefusedRule || out != nil || ce.Hint == "" {
		t.Fatalf("%v %v", out, err)
	}
	if p.g.PreflightLedger.Of(p.g.Defs["researcher"]) != nil {
		t.Fatal("a refused score recorded a result")
	}
}

// More old refusals than the guard ever scanned, and a pile of pending entries with no paths, must not hold back a run that began after them.
func TestScoreIsNotHeldBackByAThousandOldRefusals(t *testing.T) {
	p, fe, body, sid := pathsRig(t, 1, []string{"clusters/**"})
	fe.paths[sid] = []string{"clusters/dev/app.yaml"}
	finish(p, sid)
	ob := p.g.Core.Outbox.(*core.MemoryOutbox)
	ob.Now = func() time.Time { return t0.Add(-72 * time.Hour) }
	entry := core.Entry{Op: "outcome", Body: map[string]any{"result": "opened PR", "effect": map[string]any{"repo": "o/r", "pr": float64(3), "paths": []any{"secrets/prod.yaml"}}}}
	for i := 0; i < 1200; i++ {
		_, _ = ob.Add(ctx, entry, "refused", "core said no")
	}
	out, err := p.g.PreflightScore(ctx, p.person(adminID), body, "")
	if err != nil || out["passed"] != true {
		t.Fatalf("%v %v", out, err)
	}
}

// countingOutbox counts the guards begun (each is one Quiesce).
type countingOutbox struct {
	*core.MemoryOutbox
	mu       sync.Mutex
	quiesces int
}

func (c *countingOutbox) Quiesce(ctx context.Context, fn func(core.OutboxReader) error) error {
	c.mu.Lock()
	c.quiesces++
	c.mu.Unlock()
	return c.MemoryOutbox.Quiesce(ctx, fn)
}

// twoCases adds a second case and a second finished run of the researcher to pathsRig's.
func twoCases(t *testing.T, p *peopleRig, body map[string]any, sid string) (map[string]any, string) {
	t.Helper()
	c2 := *p.g.PreflightCases["c1"]
	c2.ID = "c2"
	p.g.PreflightCases["c2"] = &c2
	cand := *p.g.Defs["researcher"]
	cand.Name = "pf-researcher-abcdef02"
	view, err := p.g.RunAgentAs(ctx, adminID, "", "researcher", &cand, dispatch.Fingerprint(p.g.Defs["researcher"]), ptr("go"))
	if err != nil {
		t.Fatal(err)
	}
	sid2 := view["session"].(string)
	finish(p, sid2)
	return map[string]any{"agent": "researcher", "cases": []any{
		map[string]any{"case": "c1", "sessions": []any{sid}}, map[string]any{"case": "c2", "sessions": []any{sid2}}}}, sid2
}

// One guard spans the whole score, not one per case: a request with two cases begins it once, and a write that is delivered while the first
// case's paths are read blocks the whole score.
func TestOneOutboxGuardAroundAWholeScore(t *testing.T) {
	p, _, body, sid := pathsRig(t, 0, []string{"clusters/**"})
	finish(p, sid)
	body2, _ := twoCases(t, p, body, sid)
	co := &countingOutbox{MemoryOutbox: p.g.Core.Outbox.(*core.MemoryOutbox)}
	p.g.Core.Outbox = co
	out, err := p.g.PreflightScore(ctx, p.person(adminID), body2, "")
	if err != nil || out["finished"] != true || out["passed"] != true || co.quiesces != 1 {
		t.Fatalf("%v %v (%d guards)", out, err, co.quiesces)
	}
	h := &effectsHook{fakeEffects: fakeEffects{paths: map[string][]string{}}}
	p.g.Effects = h
	calls := 0
	h.during = func() {
		if calls++; calls == 1 { // while the first case's session is being read
			id, _ := co.Add(ctx, core.Entry{Op: "outcome", DecisionID: "d-5", Body: map[string]any{"effect": map[string]any{"paths": []any{"secrets/x.yaml"}}}}, "core-unavailable", "")
			_ = co.Done(ctx, id, nil)
		}
	}
	p.g.PreflightLedger = &dispatch.PreflightLedger{}
	p.g.Preflight = p.g.PreflightLedger.Of
	out, err = p.g.PreflightScore(ctx, p.person(adminID), body2, "")
	var ce *dispatch.ControlError
	if !errors.As(err, &ce) || ce.Rule != core.OutboxPendingRule || out != nil || p.g.PreflightLedger.Of(p.g.Defs["researcher"]) != nil {
		t.Fatalf("%v %v", out, err)
	}
}

// A call of a scored session that is still running has not yet put its outcome in Clearance or the outbox, and a session whose outcome is
// stored counts as finished even then: the score holds each session's operation lock (the one a call holds until its outcome is delivered or
// queued), refuses while a call has it, and keeps it while it scores so none can start.
func TestScoreIsRefusedWhileACallOfARunIsInFlight(t *testing.T) {
	p, fe, body, sid := pathsRig(t, 0, []string{"clusters/**"})
	fe.paths[sid] = nil
	// the run ended without handing a result back: its stored outcome, not a result row, makes the case finished
	s := p.store.Get(sid)
	s.Lock()
	s.Outcome = map[string]any{"status": "expired"}
	s.Unlock()
	rel := s.Serial() // a call of the session is running: its write is made, its outcome not yet delivered
	out, err := p.g.PreflightScore(ctx, p.person(adminID), body, "")
	var ce *dispatch.ControlError
	if !errors.As(err, &ce) || ce.Status != 503 || ce.Rule != dispatch.InFlightRule || out != nil {
		t.Fatalf("%v %v", out, err)
	}
	if len(fe.calls) != 0 || p.g.PreflightLedger.Of(p.g.Defs["researcher"]) != nil {
		t.Fatal("a refused score read or recorded")
	}
	rel()                                                                                                       // the call ended: the outcome is delivered or queued
	if out, err = p.g.PreflightScore(ctx, p.person(adminID), body, ""); err != nil || out["finished"] != true { // (the verifier fails: no answer text; the score is made)
		t.Fatalf("%v %v", out, err)
	}
	// the locks are let go when the score ends (a call can run again), and a session named twice is not refused for its own lock
	rel2, ok := s.TrySerial()
	if !ok {
		t.Fatal("the score kept the session's lock")
	}
	rel2()
	dup := map[string]any{"agent": "researcher", "cases": []any{map[string]any{"case": "c1", "sessions": []any{sid, sid}}}}
	if out, err = p.g.PreflightScore(ctx, p.person(adminID), dup, ""); err != nil || out["finished"] != true {
		t.Fatalf("%v %v", out, err)
	}
}

// busyBox is an outbox whose add lock cannot be taken.
type busyBox struct{ *core.MemoryOutbox }

func (busyBox) Quiesce(context.Context, func(core.OutboxReader) error) error { return core.BusyError() }

// When the outbox is busy the score is refused (503 CORE-OUTBOX-BUSY), nothing is recorded, and the sessions' locks the score took are let go:
// a call of the run can run again at once.
func TestScoreIsRefusedWhenTheOutboxIsBusyAndLetsTheSessionGo(t *testing.T) {
	p, fe, body, sid := pathsRig(t, 0, nil)
	finish(p, sid)
	p.g.Core.Outbox = busyBox{p.g.Core.Outbox.(*core.MemoryOutbox)}
	out, err := p.g.PreflightScore(ctx, p.person(adminID), body, "")
	var ce *dispatch.ControlError
	if !errors.As(err, &ce) || ce.Status != 503 || ce.Rule != core.OutboxBusyRule || out != nil {
		t.Fatalf("%v %v", out, err)
	}
	if len(fe.calls) != 0 || p.g.PreflightLedger.Of(p.g.Defs["researcher"]) != nil {
		t.Fatal("a refused score read or recorded")
	}
	rel, ok := p.store.Get(sid).TrySerial()
	if !ok {
		t.Fatal("the refused score kept the session's lock")
	}
	rel()
}

// A model request the proxy accepted streams without the session's lock and charges after it: while one is out the run's tokens are not
// final, so the score is refused; once it has reported the charge is in the total the score reads (after the sessions are held).
func TestScoreIsRefusedWhileAModelRequestOfARunIsOutAndReadsItsChargeAfterwards(t *testing.T) {
	p, fe, body, sid := pathsRig(t, 0, nil)
	finish(p, sid)
	s := p.store.Get(sid)
	s.ModelStart()
	out, err := p.g.PreflightScore(ctx, p.person(adminID), body, "")
	var ce *dispatch.ControlError
	if !errors.As(err, &ce) || ce.Status != 503 || ce.Rule != dispatch.InFlightRule || out != nil || len(fe.calls) != 0 {
		t.Fatalf("%v %v", out, err)
	}
	if rel, ok := s.TrySerial(); !ok {
		t.Fatal("the refused score kept the session's lock")
	} else {
		rel()
	}
	// the request reports: 5,000 tokens charged against the case's budget of 1,000
	s.Lock()
	s.Usage["charged_tokens"] = 5000
	s.Unlock()
	s.ModelEnd()
	out, err = p.g.PreflightScore(ctx, p.person(adminID), body, "")
	if err != nil || out["passed"] != false {
		t.Fatalf("%v %v", out, err)
	}
	if r := scoreOf(t, out)["reasons"].([]string); len(r) != 1 || r[0] != "5000 tokens (budget 1000)" {
		t.Fatalf("%v", r)
	}
}

// The cut-off for a refused outbox entry is the earliest session of the cases that are scored: a case still running (older, and not read)
// does not widen it, so a refusal between the two does not hold back the case that is ready.
func TestAnUnfinishedCaseDoesNotWidenTheRefusedEntryCutoff(t *testing.T) {
	p, _, body, sid := pathsRig(t, 0, nil)
	finish(p, sid)
	body2, sid2 := twoCases(t, p, body, sid)
	delete(p.results.Rows, sid2) // the second run has not finished
	s2 := p.store.Get(sid2)
	s2.Lock()
	s2.CreatedAt = t0.Add(-48 * time.Hour) // older than the first
	s2.Unlock()
	ob := p.g.Core.Outbox.(*core.MemoryOutbox)
	ob.Now = func() time.Time { return t0.Add(-24 * time.Hour) } // after the unfinished run began, before the scored one
	_, _ = ob.Add(ctx, core.Entry{Op: "outcome", DecisionID: "d-3", Body: map[string]any{"effect": map[string]any{"paths": []any{"secrets/x.yaml"}}}}, "refused", "no")
	out, err := p.g.PreflightScore(ctx, p.person(adminID), body2, "")
	if err != nil || out["finished"] != false {
		t.Fatalf("%v %v", out, err)
	}
	sc := out["scores"].([]any)
	if sc[0].(map[string]any)["finished"] != true || sc[1].(map[string]any)["finished"] != false {
		t.Fatalf("%v", sc)
	}
	// once the second run is ready too, it is scored and the refusal could be its: refused
	finish(p, sid2)
	if _, err = p.g.PreflightScore(ctx, p.person(adminID), body2, ""); ctlRule(err) != core.OutcomeRefusedRule {
		t.Fatalf("%v", err)
	}
}

// The fix for the live 503: the score's reads of clearance-api carry the gateway's own Clearance token and no on-behalf-of header,
// never the caller's bearer token (its audience is the gateway's, which clearance-api refuses), whoever the caller is: a person, or a
// delegate naming one. The fake answers 401 to any other credential, as clearance-api does, and every read names the scored session.
func TestScoreReadsClearanceWithTheGatewaysOwnIdentityNotTheCallers(t *testing.T) {
	for name, caller := range map[string]struct{ who, kind, obo string }{
		"a person":                  {adminID, "", ""},
		"a delegate naming someone": {delegateID, "workload", adminID},
	} {
		p, _, body, sid := pathsRig(t, 1, []string{"clusters/**"})
		finish(p, sid)
		var tok string
		if caller.kind == "" {
			tok = p.person(caller.who)
		} else {
			tok = p.who(caller.who, caller.kind)
		}
		var mu sync.Mutex
		var seen []*http.Request
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			seen = append(seen, r.Clone(context.Background()))
			mu.Unlock()
			if r.Header.Get("Authorization") != "Bearer "+gatewayToken {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"audience"}`))
				return
			}
			_, _ = w.Write([]byte(`{"items":[{"schema":"clearance.evidence/v1","seq":12,"session":"` + sid + `","tool":"repo.pr.open","decision":"allow",` +
				`"result":"opened PR 7","effect":{"repo":"jfillman/flight-api","pr":7,"paths":["clusters/dev/app.yaml"]},` +
				`"outcome_of":{"seq":11,"hash":"aa"}}],"next":null}`))
		}))
		p.g.Effects = &core.OutcomeReader{BaseURL: srv.URL, Token: client.StaticToken(gatewayToken)}
		out, err := p.g.PreflightScore(ctx, tok, body, caller.obo)
		srv.Close()
		if err != nil || out["passed"] != true {
			t.Fatalf("%s: %v %v", name, out, err)
		}
		if len(seen) == 0 {
			t.Fatalf("%s: no read reached clearance-api", name)
		}
		for _, r := range seen {
			if got := r.Header.Get("Authorization"); got != "Bearer "+gatewayToken || got == "Bearer "+tok {
				t.Fatalf("%s: a read carried %q, not the gateway's own token", name, got)
			}
			if r.Header.Get("X-Hangar-On-Behalf-Of") != "" {
				t.Fatalf("%s: a read named a person: %v", name, r.Header)
			}
			if r.URL.Path != "/v1/evidence" || r.URL.Query().Get("session") != sid {
				t.Fatalf("%s: a read not scoped to the scored session: %s", name, r.URL)
			}
		}
	}
}

// The caller is still authorised exactly as before the read: someone who may not manage the agent is refused, and nothing is read
// with the gateway's identity on their behalf.
func TestScoreByACallerWhoMayNotManageTheAgentReadsNothing(t *testing.T) {
	p, _, body, sid := pathsRig(t, 1, []string{"clusters/**"})
	finish(p, sid)
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer srv.Close()
	p.g.Effects = &core.OutcomeReader{BaseURL: srv.URL, Token: client.StaticToken(gatewayToken)}
	if out, err := p.g.PreflightScore(ctx, p.person("user:nobody"), body, ""); err == nil || out != nil {
		t.Fatalf("%v %v", out, err)
	}
	if hits != 0 {
		t.Fatalf("%d reads were made for a caller who may not score", hits)
	}
}

// No Clearance identity of the gateway's own (no token source, or a token file that is missing or empty): the score is refused with
// its own rule and a message that names the setting, nothing is sent to clearance-api (and so no caller token either), nothing is
// recorded, and the run is untouched.
func TestScoreWithoutTheGatewaysClearanceIdentityIsAClearRefusal(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty")
	if err := os.WriteFile(empty, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]client.TokenSource{
		"no token source":    nil,
		"a missing file":     client.FileToken(filepath.Join(t.TempDir(), "absent")),
		"an empty file":      client.FileToken(empty),
		"a token with space": client.StaticToken("two words"),
	} {
		p, _, body, sid := pathsRig(t, 0, nil)
		finish(p, sid)
		hits := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits++
			_, _ = w.Write([]byte(`{"items":[],"next":null}`))
		}))
		p.g.Effects = &core.OutcomeReader{BaseURL: srv.URL, Token: src}
		out, err := p.g.PreflightScore(ctx, p.person(adminID), body, "")
		var ce *dispatch.ControlError
		if !errors.As(err, &ce) || ce.Rule != core.NoIdentityRule || ce.Status != 503 || out != nil ||
			!strings.Contains(ce.Error(), "CLEARANCE_CORE_TOKEN_FILE") {
			srv.Close()
			t.Fatalf("%s: %v %v", name, out, err)
		}
		if hits != 0 {
			srv.Close()
			t.Fatalf("%s: %d requests were sent without the gateway's identity", name, hits)
		}
		if p.g.PreflightLedger.Of(p.g.Defs["researcher"]) != nil {
			srv.Close()
			t.Fatalf("%s: a refused score recorded a result", name)
		}
		if p.g.Store.Get(sid) == nil {
			srv.Close()
			t.Fatalf("%s: the run went away", name)
		}
		srv.Close()
	}
}
