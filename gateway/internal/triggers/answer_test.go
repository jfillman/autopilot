package triggers_test

// Runs started by a person's answer (I-121), end to end on a real Postgres: the dispatch gateway, the store, the ledger and the starter are
// production code; the core and the AgentRun API are fakes. A restart is a new gateway over the same database.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jfillman/autopilot/gateway/internal/auth"
	"github.com/jfillman/autopilot/gateway/internal/core"
	"github.com/jfillman/autopilot/gateway/internal/definitions"
	"github.com/jfillman/autopilot/gateway/internal/dispatch"
	"github.com/jfillman/autopilot/gateway/internal/fakecore"
	"github.com/jfillman/autopilot/gateway/internal/pgstate"
	"github.com/jfillman/autopilot/gateway/internal/runs"
	"github.com/jfillman/autopilot/gateway/internal/session"
	"github.com/jfillman/autopilot/gateway/internal/tools"
	"github.com/jfillman/autopilot/gateway/internal/triggers"
	"github.com/jfillman/clearance/client"
)

const (
	asker    = "parachute"
	team     = "group:default/team-platform"
	tower    = "hangar-prod/tower/backend"
	original = "Bring up the app described by {\"app\": \"parachute\"}"
)

func scratchDB(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("AUTOPILOT_TEST_PG")
	if dsn == "" {
		t.Skip("no scratch Postgres (set AUTOPILOT_TEST_PG)")
	}
	bg := context.Background()
	admin, err := pgx.Connect(bg, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(bg)
	name := fmt.Sprintf("gwanswer_%d", time.Now().UnixNano())
	if _, err := admin.Exec(bg, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	t.Cleanup(func() {
		if a, err := pgx.Connect(bg, dsn); err == nil {
			_, _ = a.Exec(bg, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
			a.Close(bg)
		}
	})
	return u.String()
}

// people is a directory that can be down.
type people struct {
	mu   sync.Mutex
	in   map[string]bool
	down bool
}

func (p *people) GroupsErr(_ context.Context, person string) (map[string]bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.down {
		return nil, errors.New("the catalog is away")
	}
	if p.in[person] {
		return map[string]bool{team: true}, nil
	}
	return nil, nil
}

func (p *people) Groups(ctx context.Context, person string) map[string]bool {
	g, _ := p.GroupsErr(ctx, person)
	return g
}

func (p *people) set(person string, member bool) { p.mu.Lock(); p.in[person] = member; p.mu.Unlock() }

// crash is a process that dies at a point: the point panics, and nothing after it runs.
type crash struct{ at string }

// dying is the store and the run backend of a gateway that dies once at a named point.
type dying struct {
	dispatch.AnswerStore
	r *answerRig
}

func (d dying) Rounds(ctx context.Context, tasks []string) (map[string]int, error) {
	if f := d.r.onRounds; f != nil {
		f()
	}
	return d.AnswerStore.Rounds(ctx, tasks)
}

func (d dying) Claim(ctx context.Context, c dispatch.StartClaim) (string, int, error) {
	d.r.die("before-claim")
	s, n, err := d.AnswerStore.Claim(ctx, c)
	d.r.die("after-claim")
	return s, n, err
}

func (d dying) Decide(ctx context.Context, x dispatch.StartDecision) error {
	d.r.die("before-decide")
	err := d.AnswerStore.Decide(ctx, x)
	d.r.die("after-decide")
	return err
}

type dyingRuns struct {
	*runs.Backend
	r *answerRig
}

func (d dyingRuns) Name(s *session.Session) string {
	d.r.die("after-open")
	return d.Backend.Name(s)
}

func (d dyingRuns) Create(ctx context.Context, s *session.Session, def *definitions.Definition, in map[string]any) (string, error) {
	d.r.mu.Lock()
	d.r.inputs = append(d.r.inputs, in)
	d.r.mu.Unlock()
	if d.r.onCreate != nil {
		d.r.onCreate()
	}
	name, err := d.Backend.Create(ctx, s, def, in)
	if err == nil && d.r.lostCreate.Swap(false) {
		return "", errors.New("the API server's answer was lost")
	}
	return name, err
}

type answerRig struct {
	t      *testing.T
	st     *pgstate.State
	inbox  *pgstate.Inbox
	fc     *fakecore.Core
	api    *runs.FakeStore
	dir    *people
	defs   map[string]*definitions.Definition
	tokens auth.Static
	m      *triggers.Recorder
	clock  atomic.Int64

	g     *dispatch.Gateway
	store *session.Store
	a     *triggers.AnswerStarter

	mu         sync.Mutex
	dieAt      string
	opens      []*client.EvaluationRequest
	refuse     string // a rule the core refuses an open with
	inputs     []map[string]any
	lostCreate atomic.Bool
	onCreate   func()
	onRounds   func()
}

func (r *answerRig) die(at string) {
	r.mu.Lock()
	hit := r.dieAt == at
	if hit {
		r.dieAt = ""
	}
	r.mu.Unlock()
	if hit {
		panic(crash{at})
	}
}

func (r *answerRig) now() time.Time          { return time.Unix(0, r.clock.Load()).UTC() }
func (r *answerRig) advance(d time.Duration) { r.clock.Add(int64(d)) }

func askerDef(t *testing.T, trigger string, mod ...string) *definitions.Definition {
	t.Helper()
	raw, err := os.ReadFile("../../../agents/" + asker + ".yaml")
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Replace(string(raw), "triggers: [ { type: manual } ]", "triggers: [ { type: manual }"+trigger+" ]", 1)
	for i := 0; i+1 < len(mod); i += 2 {
		if !strings.Contains(s, mod[i]) {
			t.Fatalf("the definition has no %q", mod[i])
		}
		s = strings.Replace(s, mod[i], mod[i+1], 1)
	}
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/"+asker+".yaml", []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	defs, err := definitions.LoadDir(dir, tools.Default())
	if err != nil {
		t.Fatal(err)
	}
	return defs[asker]
}

func newAnswerRig(t *testing.T, trigger string, mod ...string) *answerRig {
	t.Helper()
	r := &answerRig{t: t, fc: fakecore.New(), api: runs.NewFakeStore(), dir: &people{in: map[string]bool{"user:alice": true, "user:bob": true}},
		tokens: auth.Static{}, m: &triggers.Recorder{}}
	r.api.GoneWhenAbsent = true
	t.Cleanup(r.fc.Close)
	st, err := pgstate.Open(context.Background(), scratchDB(t), 8)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close(context.Background()) })
	r.st, r.inbox = st, pgstate.NewInbox(st)
	r.clock.Store(time.Now().Truncate(time.Microsecond).UnixNano())
	r.defs = map[string]*definitions.Definition{asker: askerDef(t, trigger, mod...)}
	r.fc.Decide = func(req *client.EvaluationRequest) client.EvaluationResult {
		id := "d-" + fmt.Sprint(time.Now().UnixNano())
		ok := client.EvaluationResult{Decision: true, DecisionID: &id, Record: &client.RecordRef{Seq: 1, Hash: "h"}, Context: client.DecisionContext{Message: "allowed"}}
		if req.Action.Name != "session.open" {
			return ok
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		r.opens = append(r.opens, req)
		if r.refuse != "" {
			return fakecore.Deny(r.refuse, "not now", client.Spend{})
		}
		d, task := req.Context.Agent, req.Action.Properties.TaskID
		if task == "" {
			task = "t-" + req.Context.NewSessionID[2:]
		}
		ok.Context.Grant = &client.Grant{Session: req.Context.NewSessionID, TaskID: task, Principal: req.Subject.ID, Agent: d.Name, Limits: d.Limits,
			ExpiresAt: req.Context.Now.Add(time.Duration(d.Limits.TTLMinutes) * time.Minute)}
		return ok
	}
	r.restart()
	return r
}

// restart is a new gateway over the same database.
func (r *answerRig) restart() {
	r.t.Helper()
	sctx, cancel := context.WithCancel(context.Background())
	r.t.Cleanup(cancel)
	store, err := session.NewStore(sctx, pgstate.NewSessions(sctx, r.st))
	if err != nil {
		r.t.Fatal(err)
	}
	g, err := dispatch.New(r.defs, store, core.New(r.fc.Client(2*time.Second), core.NewMemoryOutbox(), false), r.tokens, tools.Default(), map[string]dispatch.Handler{})
	if err != nil {
		r.t.Fatal(err)
	}
	g.Now = r.now
	g.SetRuns(dyingRuns{&runs.Backend{Store: r.api}, r})
	g.SetInbox(r.inbox, r.dir, []string{tower})
	g.Holds = pgstate.NewHolds(r.st)
	g.OnPersistError = func(err error) { r.t.Errorf("sessions not saved: %v", err) }
	a := triggers.NewAnswerStarter(sctx, g, dying{r.inbox, r}, r.m, nil, time.Hour)
	g.Answers, g.OnAnswered = r.inbox, a.Answered
	r.g, r.store, r.a = g, store, a
}

func (r *answerRig) person(id string) string {
	r.tokens["tok:"+id] = &dispatch.Principal{ID: id, Kind: "user", TierCeiling: 1}
	return "tok:" + id
}

func (r *answerRig) start(person string) string {
	r.t.Helper()
	out, err := r.g.RunAgent(context.Background(), r.person(person), asker, original, "", nil, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	return out["session"].(string)
}

func (r *answerRig) call(sid, tool string, args map[string]any) map[string]any {
	r.t.Helper()
	id := runs.Principal(runs.RunName(sid))
	r.tokens["run:"+sid] = &dispatch.Principal{ID: id, Kind: "workload", TierCeiling: 1, Pod: runs.PodName}
	res, err := r.g.Call(context.Background(), "run:"+sid, sid, tool, args)
	if err != nil || !res.OK {
		r.t.Fatalf("%s: %v %+v", tool, err, res)
	}
	return res.Data.(map[string]any)
}

func (r *answerRig) ask(sid, question string) string {
	r.t.Helper()
	return r.call(sid, "human.request", map[string]any{"question": question})["request"].(string)
}

func (r *answerRig) read(sid, id string) {
	r.t.Helper()
	r.call(sid, "human.request.get", map[string]any{"request": id})
}

// finish ends a run as its own run_finish does.
func (r *answerRig) finish(sid string) {
	r.t.Helper()
	if err := r.store.Flush(context.Background(), r.store.CloseTouchedBy(sid, session.CloseReason{Control: session.CloseFinish, At: r.now()})...); err != nil {
		r.t.Fatal(err)
	}
}

func (r *answerRig) answer(person, id, text string) map[string]any {
	r.t.Helper()
	out, err := r.g.HumanAnswer(context.Background(), r.person(person), id, text, "")
	if err != nil {
		r.t.Fatal(err)
	}
	return out["start"].(map[string]any)
}

func (r *answerRig) see(person, id string) map[string]any {
	r.t.Helper()
	out, err := r.g.HumanRequestFor(context.Background(), r.person(person), id, "")
	if err != nil {
		r.t.Fatal(err)
	}
	st, _ := out["start"].(map[string]any)
	return st
}

func (r *answerRig) want(st map[string]any, state string, reason any) {
	r.t.Helper()
	if st["state"] != state || st["reason"] != reason {
		r.t.Fatalf("start is %v/%v (%v), want %s/%v", st["state"], st["reason"], st["message"], state, reason)
	}
	if (state == dispatch.StartWaiting || state == dispatch.StartNotStarted) && st["message"] == nil {
		r.t.Fatal("the person is not told why")
	}
}

// created is how many runs were ever made.
func (r *answerRig) created() int { return len(r.api.Manifests) + len(r.api.Deleted) }

func (r *answerRig) rounds(task string) int {
	n, err := r.inbox.Rounds(context.Background(), []string{task})
	if err != nil {
		r.t.Fatal(err)
	}
	return n[task]
}

func (r *answerRig) task(sid string) string {
	s := r.store.Get(sid)
	s.Lock()
	defer s.Unlock()
	return s.TaskID
}

func (r *answerRig) ledger(asking string) *triggers.Row {
	r.t.Helper()
	row, err := pgstate.NewTriggers(r.st).Get(context.Background(), asker, triggers.AnswerKey(asking))
	if err != nil {
		r.t.Fatal(err)
	}
	return row
}

func (r *answerRig) wantLedger(asking, state string) {
	r.t.Helper()
	if row := r.ledger(asking); row == nil || row.State != state || row.Via != "answer" {
		r.t.Fatalf("the ledger says %+v, want %s", row, state)
	}
}

const withAnswer = ", { type: answer }"

// One answer, one run: in the asking run's task, as the person who answered, with the original input unchanged and the reply marked.
func TestAnAnswerStartsTheNextRunInTheSameTaskAsThePersonWhoAnswered(t *testing.T) {
	r := newAnswerRig(t, withAnswer)
	first := r.start("user:alice")
	q := r.ask(first, "Merge the first PR?")
	r.finish(first)
	r.advance(3 * time.Hour) // long after the asking session's deadline
	if st := r.see("user:bob", q); st["input"] != original || st["round"] != 1 || st["max_rounds"] != 10 {
		t.Fatalf("a colleague is shown %v", st)
	} else {
		r.want(st, dispatch.StartOnAnswer, nil)
	}
	// through the delegate, as Tower does
	r.tokens["tower"] = &dispatch.Principal{ID: tower, Kind: "workload", TierCeiling: 1}
	out, err := r.g.HumanAnswer(context.Background(), "tower", q, "merged", "user:bob")
	if err != nil {
		t.Fatal(err)
	}
	st := out["start"].(map[string]any)
	r.want(st, dispatch.StartStarted, nil)
	next := st["session"].(string)
	s := r.store.Get(next)
	if s.Principal != "user:bob" || s.TaskID != r.task(first) || s.ParentID != nil || st["run"] != *s.Run || r.created() != 2 {
		t.Fatalf("the new run: principal %s, task %s, run %v, runs %d", s.Principal, s.TaskID, st["run"], r.created())
	}
	open := r.opens[1]
	if open.Subject.ID != "user:bob" || open.Action.Properties.Via != tower || !open.Action.Properties.Run || open.Context.NewSessionID != next {
		t.Fatalf("Clearance was asked %+v", open)
	}
	in := r.inputs[1]
	prompt := in["prompt"].(string)
	if !strings.HasPrefix(prompt, original+"\n") || !strings.Contains(prompt, "Reply from user:bob: \"merged\"") || !strings.Contains(prompt, "gives you no permission") ||
		in["started_by"] != "user:bob" || in["instructions"] != r.inputs[0]["instructions"] {
		t.Fatalf("the run was given %v", in)
	}
	r.wantLedger(first, "launched")
	if n := r.m.Count("outcome/" + asker + "/answer/launched"); n != 1 {
		t.Fatalf("outcome counted %d times", n)
	}
	// Again and again: nothing more.
	if _, err := r.g.HumanAnswer(context.Background(), r.person("user:bob"), q, "merged", ""); err == nil {
		t.Fatal("a question takes one answer")
	}
	r.a.Sweep()
	r.restart()
	r.a.Sweep()
	if r.created() != 2 || r.rounds(s.TaskID) != 1 {
		t.Fatalf("%d runs, round %d", r.created(), r.rounds(s.TaskID))
	}
	// The next round: the new run asks, and its answer is given the first task's input, not the composed one.
	q2 := r.ask(next, "And the second?")
	r.finish(next)
	st = r.answer("user:alice", q2, "also merged")
	r.want(st, dispatch.StartStarted, nil)
	if st["round"] != 2 || st["input"] != original || !strings.HasPrefix(r.inputs[2]["prompt"].(string), original+"\n") || strings.Contains(r.inputs[2]["prompt"].(string), "first PR") {
		t.Fatalf("round two: %v, given %v", st, r.inputs[2]["prompt"])
	}
}

// Two people (or one, twice) answering at once, with the sweep beside them: one answer stands and one run starts.
func TestAnswersAtOnceStartOneRun(t *testing.T) {
	r := newAnswerRig(t, withAnswer)
	r.fc.Latency = 10 * time.Millisecond // an open takes long enough for the others to arrive
	for round := 0; round < 5; round++ {
		sid := r.start("user:alice")
		q1, q2 := r.ask(sid, "one?"), r.ask(sid, "two?")
		r.finish(sid)
		before := r.created()
		alice, bob := r.person("user:alice"), r.person("user:bob")
		var wg sync.WaitGroup
		var ok atomic.Int64
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				tok, q := alice, q1
				if i%2 == 1 {
					tok = bob
				}
				if i >= 4 {
					q = q2
				}
				if _, err := r.g.HumanAnswer(context.Background(), tok, q, "yes", ""); err == nil {
					ok.Add(1)
				}
				r.a.Sweep()
			}()
		}
		wg.Wait()
		if ok.Load() != 2 || r.created() != before+1 {
			t.Fatalf("%d answers stood and %d runs started", ok.Load(), r.created()-before)
		}
		for _, q := range []string{q1, q2} {
			r.want(r.see("user:alice", q), dispatch.StartStarted, nil)
		}
	}
}

// The process dies in each gap between save, claim, open, launch and decide. Whatever the point, after the restart there is one run, under
// the id the claim wrote, and one round is used.
func TestARestartInEveryGapStartsOneRunUnderTheClaimedID(t *testing.T) {
	for _, at := range []string{"before-claim", "after-claim", "after-open", "lost-create", "before-decide", "after-decide"} {
		t.Run(at, func(t *testing.T) {
			r := newAnswerRig(t, withAnswer)
			sid := r.start("user:alice")
			q := r.ask(sid, "go?")
			r.finish(sid)
			if at == "lost-create" {
				r.lostCreate.Store(true)
			} else {
				r.dieAt = at
			}
			r.answer("user:alice", q, "yes")
			if r.dieAt != "" {
				t.Fatal("the point was never reached")
			}
			claimed := ""
			if row := r.ledger(sid); row != nil && row.Session != nil {
				claimed = *row.Session
			} else if at != "before-claim" {
				t.Fatal("the new session's id is not on the claim")
			}
			r.advance(time.Minute)
			r.restart()
			r.a.Sweep()
			r.a.Sweep()
			st := r.see("user:alice", q)
			r.want(st, dispatch.StartStarted, nil)
			if claimed != "" && st["session"] != claimed {
				t.Fatalf("started as %v, claimed as %s", st["session"], claimed)
			}
			if r.created() != 2 || r.rounds(r.task(sid)) != 1 || len(r.api.Deleted) != 0 {
				t.Fatalf("%d runs, %d rounds, deleted %v", r.created(), r.rounds(r.task(sid)), r.api.Deleted)
			}
			r.wantLedger(sid, "launched")
			for _, o := range r.opens[1:] {
				if o.Context.NewSessionID != st["session"] {
					t.Fatalf("Clearance was asked for %s and for %v", o.Context.NewSessionID, st["session"])
				}
			}
		})
	}
}

// Clearance away after the claim: the person is told, every retry asks for the same id, and an id is never handed to another session.
func TestClearanceAwayIsRetriedUnderTheSameID(t *testing.T) {
	r := newAnswerRig(t, withAnswer)
	sid := r.start("user:alice")
	q := r.ask(sid, "go?")
	r.finish(sid)
	r.dieAt = "after-claim" // the answer's own record needs the core, so it goes away once the claim is written
	r.answer("user:alice", q, "yes")
	claimed := *r.ledger(sid).Session
	r.fc.Down.Store(true)
	r.restart()
	r.a.Sweep()
	st := r.see("user:alice", q)
	r.want(st, dispatch.StartWaiting, "clearance-unreachable")
	if st["session"] != claimed || r.created() != 1 {
		t.Fatalf("waiting as %v with %d runs", st["session"], r.created())
	}
	if other := r.store.NewID(); other == claimed {
		t.Fatal("a claimed id was handed out again")
	}
	r.a.Sweep()
	r.fc.Down.Store(false)
	r.a.Sweep()
	st = r.see("user:alice", q)
	r.want(st, dispatch.StartStarted, nil)
	if st["session"] != claimed || r.created() != 2 || r.rounds(r.task(sid)) != 1 {
		t.Fatalf("started as %v (claimed %s), %d runs", st["session"], claimed, r.created())
	}
}

// A run that asked reads answers itself. One of two read: a new run. Both: none. While it is going: nothing starts.
func TestAnAnswerTheAskingRunReadNeedsNoOtherRun(t *testing.T) {
	for _, reads := range []string{"first", "second", "both"} {
		t.Run(reads, func(t *testing.T) {
			both := reads == "both"
			r := newAnswerRig(t, withAnswer)
			sid := r.start("user:alice")
			q1 := r.ask(sid, "one?")
			r.advance(time.Second)
			q2 := r.ask(sid, "two?")
			r.want(r.answer("user:alice", q1, "1"), dispatch.StartWaiting, "run-active")
			r.want(r.answer("user:alice", q2, "2"), dispatch.StartWaiting, "run-active")
			if reads != "second" {
				r.read(sid, q1)
			}
			if reads != "first" {
				r.read(sid, q2)
			}
			r.a.Sweep()
			if r.created() != 1 {
				t.Fatal("a run started beside the one that asked")
			}
			r.finish(sid)
			r.a.Sweep()
			if both {
				r.want(r.see("user:alice", q2), dispatch.StartNotStarted, "read")
				r.wantLedger(sid, "deduped")
			} else {
				r.want(r.see("user:alice", q2), dispatch.StartStarted, nil)
			}
			if want := map[bool]int{false: 2, true: 1}[both]; r.created() != want || r.rounds(r.task(sid)) != want-1 {
				t.Fatalf("%d runs", r.created())
			}
		})
	}
}

// Reading a question of the task from the next run is not the asking run's read.
func TestAReadByTheNextRunIsNotTheAskersAndReachesEarlierAnswers(t *testing.T) {
	r := newAnswerRig(t, withAnswer)
	sid := r.start("user:alice")
	q := r.ask(sid, "one?")
	r.finish(sid)
	next := r.answer("user:bob", q, "the reply")["session"].(string)
	if got := r.call(next, "human.request.get", map[string]any{"request": q}); got["answer"] != "the reply" || got["start"] != nil {
		t.Fatalf("the next run reads %v", got)
	}
	var read bool
	if err := r.st.Pool.QueryRow(context.Background(), "SELECT record->'start' ? 'read_at' FROM gateway_human_requests WHERE id = $1", q).Scan(&read); err != nil || read {
		t.Fatalf("marked read: %v %v", read, err)
	}
	q2 := r.ask(next, "two?")
	r.finish(next)
	r.answer("user:bob", q2, "ok")
	if p := r.inputs[2]["prompt"].(string); !strings.Contains(p, "Asked earlier in this task (human.request.get reads them): "+q) {
		t.Fatalf("the third run does not know the first question: %s", p)
	}
}

// Two questions: the first answer starts nothing, the second starts one run, as the person who gave the last answer.
func TestARunStartsWhenEveryQuestionIsAnsweredOrExpired(t *testing.T) {
	r := newAnswerRig(t, ", { type: answer, keepFor: 2h }")
	sid := r.start("user:alice")
	q1, q2 := r.ask(sid, "one?"), r.ask(sid, "two?")
	r.finish(sid)
	r.want(r.answer("user:alice", q2, "second"), dispatch.StartWaiting, "question-open")
	r.want(r.see("user:alice", q1), dispatch.StartOnAnswer, nil)
	r.a.Sweep()
	if r.created() != 1 {
		t.Fatal("started with a question open")
	}
	r.advance(time.Minute)
	st := r.answer("user:bob", q1, "first")
	r.want(st, dispatch.StartStarted, nil)
	if s := r.store.Get(st["session"].(string)); s.Principal != "user:bob" || r.created() != 2 {
		t.Fatalf("runs as %s", s.Principal)
	}
	if p := r.inputs[1]["prompt"].(string); !strings.Contains(p, "Reply from user:alice: \"second\"") || !strings.Contains(p, "Reply from user:bob: \"first\"") {
		t.Fatalf("given %s", p)
	}
	// One never answered: the run starts when it expires, and says so.
	sid = r.start("user:alice")
	q3 := r.ask(sid, "three?")
	r.advance(time.Minute)
	q4 := r.ask(sid, "four?")
	r.finish(sid)
	r.want(r.answer("user:alice", q3, "third"), dispatch.StartWaiting, "question-open")
	r.advance(2*time.Hour - time.Second)
	r.a.Sweep()
	if r.created() != 3 {
		t.Fatal("started before the question expired")
	}
	r.advance(time.Second)
	r.a.Sweep()
	r.want(r.see("user:alice", q3), dispatch.StartStarted, nil)
	if p := r.inputs[3]["prompt"].(string); !strings.Contains(p, "Question "+q4+": \"four?\"\nNot answered.") {
		t.Fatalf("given %s", p)
	}
}

// keepFor is counted from the question, not the session; after it the question cannot be answered and nothing starts.
func TestAQuestionIsKeptForKeepFor(t *testing.T) {
	r := newAnswerRig(t, ", { type: answer, keepFor: 2h }")
	sid := r.start("user:alice")
	q := r.ask(sid, "go?")
	r.finish(sid)
	r.advance(2 * time.Hour)
	_, err := r.g.HumanAnswer(context.Background(), r.person("user:alice"), q, "yes", "")
	var ie *dispatch.InboxError
	if !errors.As(err, &ie) || ie.Rule != "HR-EXPIRED" {
		t.Fatalf("answered after keepFor: %v", err)
	}
	r.want(r.see("user:alice", q), dispatch.StartNotStarted, "expired")
	r.a.Sweep()
	if r.created() != 1 {
		t.Fatal("a run started")
	}
	// The original input goes with the question, 30 days after it expired.
	r.advance(dispatch.InboxRetention + time.Second)
	if _, err := r.inbox.Prune(context.Background(), r.now().Add(-dispatch.InboxRetention)); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.inbox.Get(context.Background(), q); got != nil {
		t.Fatal("the question outlived its retention")
	}
}

// A person ends, closes or freezes the asking run: its questions close, an answer given before starts nothing, and neither does one after.
func TestAPersonStoppingTheAskingRunClosesItsQuestions(t *testing.T) {
	stops := map[string]func(r *answerRig, sid string) error{
		"end": func(r *answerRig, sid string) error {
			_, err := r.g.EndSession(context.Background(), r.person("user:bob"), sid, "wrong app", "")
			return err
		},
		"freeze": func(r *answerRig, sid string) error {
			_, err := r.g.FreezeSession(context.Background(), r.person("user:bob"), sid, "wait", "")
			return err
		},
		"close": func(r *answerRig, sid string) error {
			_, err := r.g.CloseSession(context.Background(), r.person("user:alice"), sid, "done")
			return err
		},
	}
	for name, stop := range stops {
		for _, crashed := range []bool{false, true} { // crashed: the stop was saved, and the process died before the questions were closed
			t.Run(fmt.Sprint(name, "/crashed=", crashed), func(t *testing.T) {
				r := newAnswerRig(t, withAnswer)
				r.advance(-72 * time.Hour) // so a restart does not load the closed session: it is read from its row
				sid := r.start("user:alice")
				task := r.task(sid)
				q1, q2 := r.ask(sid, "one?"), r.ask(sid, "two?")
				r.answer("user:alice", q1, "yes")
				if crashed {
					r.g.Answers, r.g.OnAnswered = nil, nil
				}
				if err := stop(r, sid); err != nil {
					t.Fatal(err)
				}
				if crashed {
					r.restart()
				}
				_, err := r.g.HumanAnswer(context.Background(), r.person("user:alice"), q2, "yes", "")
				var ie *dispatch.InboxError
				if !errors.As(err, &ie) || ie.Rule != "HR-CLOSED" || ie.Status != 410 {
					t.Fatalf("a closed question took an answer: %v", err)
				}
				r.a.Sweep()
				r.advance(2 * time.Hour)
				r.a.Sweep()
				r.want(r.see("user:alice", q1), dispatch.StartNotStarted, "session-ended")
				r.want(r.see("user:alice", q2), dispatch.StartNotStarted, "session-ended")
				if list, _ := r.g.HumanRequests(context.Background(), r.person("user:alice"), ""); len(list) != 0 {
					t.Fatalf("still listed: %v", list)
				}
				if r.created() != 1 || r.rounds(task) != 0 {
					t.Fatal("a run started")
				}
			})
		}
	}
}

// The breaker tripping is not a person's freeze: the question stays open and its answer starts a run once the session is over.
func TestATrippedBreakerIsNotAPersonsFreeze(t *testing.T) {
	r := newAnswerRig(t, withAnswer)
	sid := r.start("user:alice")
	q := r.ask(sid, "go?")
	s := r.store.Get(sid)
	s.Lock()
	s.Trip("5 denied calls")
	s.Unlock()
	r.advance(2 * time.Hour)
	r.want(r.answer("user:alice", q, "yes"), dispatch.StartStarted, nil)
}

// The limit is the task's: it is told ahead, the answer past it is saved and starts nothing, and a run a person starts does not change it.
func TestTheRoundLimitIsTheTasks(t *testing.T) {
	r := newAnswerRig(t, ", { type: answer, maxRounds: 2 }")
	sid := r.start("user:alice")
	task := r.task(sid)
	for i := 1; i <= 2; i++ {
		q := r.ask(sid, "go?")
		r.finish(sid)
		if st := r.see("user:alice", q); st["round"] != i || st["reason"] != nil {
			t.Fatalf("before round %d: %v", i, st)
		}
		st := r.answer("user:alice", q, "yes")
		r.want(st, dispatch.StartStarted, nil)
		if st["round"] != i || st["max_rounds"] != 2 {
			t.Fatalf("round %d is shown as %v of %v", i, st["round"], st["max_rounds"])
		}
		sid = st["session"].(string)
	}
	r.start("user:alice") // another task
	q := r.ask(sid, "go?")
	r.finish(sid)
	r.want(r.see("user:alice", q), dispatch.StartOnAnswer, "round-limit")
	n := r.created()
	r.want(r.answer("user:alice", q, "yes"), dispatch.StartNotStarted, "round-limit")
	if r.created() != n || r.rounds(task) != 2 {
		t.Fatalf("%d runs more, %d rounds", r.created()-n, r.rounds(task))
	}
	r.wantLedger(sid, "braked")
	if got, _ := r.inbox.Get(context.Background(), q); got.Answer == nil || *got.Answer != "yes" {
		t.Fatal("the answer was not saved")
	}
}

// Two sessions of one task with one round left, claimed at once on their own connections: one is claimed, and the other's row is not left.
func TestTwoSessionsOfATaskShareTheLimitAlsoAtOnce(t *testing.T) {
	r := newAnswerRig(t, withAnswer)
	for i := 0; i < 20; i++ {
		task := fmt.Sprintf("t-%d", i)
		var wg sync.WaitGroup
		var got atomic.Int64
		for j := 0; j < 4; j++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				asking := fmt.Sprintf("s-%d-%d", i, j)
				_, round, err := r.inbox.Claim(context.Background(), dispatch.StartClaim{Agent: asker, Key: triggers.AnswerKey(asking), Asking: asking, Task: task,
					Session: "n-" + asking, MaxRounds: 2, At: r.now()})
				if err != nil {
					t.Error(err)
				}
				if round > 0 {
					got.Add(1)
				} else if r.ledger(asking) != nil {
					t.Error("a claim past the limit left its row")
				}
			}()
		}
		wg.Wait()
		if got.Load() != 2 || r.rounds(task) != 2 {
			t.Fatalf("%d claims, %d rounds", got.Load(), r.rounds(task))
		}
	}
	// and through the gateway: two sessions put in one task, answered at once
	r = newAnswerRig(t, ", { type: answer, maxRounds: 1 }")
	var qs []string
	for i := 0; i < 2; i++ {
		sid := r.start("user:alice")
		s := r.store.Get(sid)
		s.Lock()
		s.TaskID = "t-shared"
		s.Unlock()
		qs = append(qs, r.ask(sid, "go?"))
		r.finish(sid)
	}
	tok := r.person("user:alice")
	var wg sync.WaitGroup
	for _, q := range qs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := r.g.HumanAnswer(context.Background(), tok, q, "yes", ""); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if r.created() != 3 || r.rounds("t-shared") != 1 {
		t.Fatalf("%d runs, %d rounds", r.created(), r.rounds("t-shared"))
	}
}

// The claim is once per asking session in the database itself: a second claim gets the first one's id and raises nothing.
func TestASecondClaimGetsTheFirstOnesID(t *testing.T) {
	r := newAnswerRig(t, withAnswer)
	c := dispatch.StartClaim{Agent: asker, Key: "answer:s-1", Asking: "s-1", Task: "t-1", Session: "s-new", MaxRounds: 10, At: r.now()}
	if id, n, err := r.inbox.Claim(context.Background(), c); id != "s-new" || n != 1 || err != nil {
		t.Fatal(id, n, err)
	}
	c.Session = "s-other"
	if id, n, err := r.inbox.Claim(context.Background(), c); id != "s-new" || n != 1 || err != nil {
		t.Fatal(id, n, err)
	}
	if r.rounds("t-1") != 1 {
		t.Fatal("the second claim raised the counter")
	}
}

// Membership and the hold are read when the run starts. Both change between the answer (given while the asking run still goes) and the start.
func TestLeavingTheGroupOrAHoldBeforeTheStartMeansNoRun(t *testing.T) {
	hold := func(r *answerRig) {
		if _, err := r.g.HoldTriggers(context.Background(), r.person("user:bob"), asker, "broken", 1, ""); err != nil {
			r.t.Fatal(err)
		}
	}
	cases := map[string]struct {
		change         func(r *answerRig)
		reason, ledger string
	}{
		"left the group": {func(r *answerRig) { r.dir.set("user:alice", false) }, "not-allowed", "refused"},
		"held":           {hold, "held", "held"},
		"trigger gone":   {func(r *answerRig) { r.g.SetDefs(map[string]*definitions.Definition{asker: askerDef(r.t, "")}) }, "trigger-removed", "refused"},
		"refused by Clearance": {func(r *answerRig) {
			r.mu.Lock()
			r.refuse = "R099"
			r.mu.Unlock()
		}, "refused", "refused"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := newAnswerRig(t, withAnswer)
			sid := r.start("user:alice")
			q := r.ask(sid, "go?")
			r.want(r.answer("user:alice", q, "yes"), dispatch.StartWaiting, "run-active")
			c.change(r)
			r.finish(sid)
			r.a.Sweep()
			row, _ := r.inbox.Get(context.Background(), q)
			r.want(row.Start.View(), dispatch.StartNotStarted, c.reason)
			r.wantLedger(sid, c.ledger)
			if r.created() != 1 {
				t.Fatal("a run started")
			}
			// Final: undoing the change later starts nothing.
			r.dir.set("user:alice", true)
			_, _ = r.g.ReleaseTriggers(context.Background(), r.person("user:bob"), asker, "")
			r.a.Sweep()
			if r.created() != 1 {
				t.Fatal("a decided answer started a run")
			}
		})
		if name == "trigger gone" || name == "refused by Clearance" {
			continue
		}
		// The same after a crash between the open and the launch: the session is closed and nothing runs.
		t.Run(name+" after the open", func(t *testing.T) {
			r := newAnswerRig(t, withAnswer)
			sid := r.start("user:alice")
			q := r.ask(sid, "go?")
			r.finish(sid)
			r.dieAt = "after-open"
			r.answer("user:alice", q, "yes")
			next := *r.ledger(sid).Session
			r.restart()
			c.change(r)
			r.a.Sweep()
			row, _ := r.inbox.Get(context.Background(), q)
			r.want(row.Start.View(), dispatch.StartNotStarted, c.reason)
			if s := r.store.Get(next); s == nil || !s.Closed || r.created() != 1 {
				t.Fatal("the unused session is still open, or a run was made")
			}
		})
	}
}

// A gateway that starts without the agent's definition (the stored ones could not be read) decides nothing: the answer starts its run
// once the definition is there, before the claim and after it.
func TestAStartWaitsForTheDefinitionAfterARestart(t *testing.T) {
	for name, dieAt := range map[string]string{"before the claim": "before-claim", "after the open": "after-open"} {
		t.Run(name, func(t *testing.T) {
			r := newAnswerRig(t, withAnswer)
			sid := r.start("user:alice")
			q := r.ask(sid, "go?")
			r.finish(sid)
			r.dieAt = dieAt
			r.answer("user:alice", q, "yes")
			defs := r.defs
			r.defs = map[string]*definitions.Definition{}
			r.restart()
			r.a.Sweep()
			row, _ := r.inbox.Get(context.Background(), q)
			r.want(row.Start.View(), dispatch.StartWaiting, "definition-unknown")
			if r.created() != 1 {
				t.Fatal("a run started without a definition")
			}
			r.g.SetDefs(defs)
			r.a.Sweep()
			r.want(r.see("user:alice", q), dispatch.StartStarted, nil)
			if r.created() != 2 || r.rounds(r.task(sid)) != 1 {
				t.Fatal("not one run and one round")
			}
		})
	}
}

// A task's round limit holds for an answer that waited longer than counters are kept.
func TestTheRoundLimitOutlivesALongWait(t *testing.T) {
	r := newAnswerRig(t, ", { type: answer, maxRounds: 1 }")
	sid := r.start("user:alice")
	q := r.ask(sid, "one?")
	r.finish(sid)
	r.want(r.answer("user:alice", q, "yes"), dispatch.StartStarted, nil)
	next := *r.ledger(sid).Session
	q2 := r.ask(next, "two?")
	r.finish(next)
	r.dir.mu.Lock()
	r.dir.down = true
	r.dir.mu.Unlock()
	r.want(r.answer("user:alice", q2, "yes"), dispatch.StartWaiting, "groups-unknown")
	r.advance(dispatch.InboxRetention + 24*time.Hour)
	if _, err := r.inbox.Prune(context.Background(), r.now().Add(-dispatch.InboxRetention)); err != nil {
		t.Fatal(err)
	}
	r.dir.mu.Lock()
	r.dir.down = false
	r.dir.mu.Unlock()
	r.a.Sweep()
	row, _ := r.inbox.Get(context.Background(), q2)
	if row == nil {
		t.Fatal("the question is gone, so this test shows nothing")
	}
	r.want(row.Start.View(), dispatch.StartNotStarted, "round-limit")
	// Once no question is left, the counter goes too.
	r.advance(30 * 24 * time.Hour)
	if _, err := r.inbox.Prune(context.Background(), r.now().Add(-dispatch.InboxRetention)); err != nil {
		t.Fatal(err)
	}
	if n := r.rounds(r.task(sid)); n != 0 {
		t.Fatalf("the counter is still there: %d", n)
	}
}

// A run that a person ends while it is asking leaves no open question.
func TestAQuestionAskedWhileAPersonEndsTheRunIsNotLeftOpen(t *testing.T) {
	r := newAnswerRig(t, withAnswer)
	sid := r.start("user:alice")
	r.ask(sid, "before?")
	bob, ended := r.person("user:bob"), make(chan error, 1)
	var once sync.Once
	r.g.Answers = dying{r.inbox, r}
	r.onRounds = func() {
		once.Do(func() {
			go func() {
				_, err := r.g.EndSession(context.Background(), bob, sid, "wrong app", "")
				ended <- err
			}()
			// Until its earlier question is closed, or that is waiting for this one to be saved.
			for end := time.Now().Add(time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
				if n, err := r.inbox.CountPending(context.Background(), sid, r.now()); err != nil || n == 0 {
					break
				}
			}
		})
	}
	id := runs.Principal(runs.RunName(sid))
	r.tokens["run:"+sid] = &dispatch.Principal{ID: id, Kind: "workload", TierCeiling: 1, Pod: runs.PodName}
	_, _ = r.g.Call(context.Background(), "run:"+sid, sid, "human.request", map[string]any{"question": "during?"})
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
	if n, err := r.inbox.CountPending(context.Background(), sid, r.now()); err != nil || n != 0 {
		t.Fatalf("%d questions are still open (%v)", n, err)
	}
}

// Once Run has returned, an answer is left to the next gateway: nothing is evaluated that the process would not wait for.
func TestAnAnswerDuringShutdownIsLeftToTheNextGateway(t *testing.T) {
	r := newAnswerRig(t, withAnswer)
	sid := r.start("user:alice")
	q := r.ask(sid, "go?")
	r.finish(sid)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a := triggers.NewAnswerStarter(ctx, r.g, dying{r.inbox, r}, r.m, nil, time.Hour)
	a.Run()
	r.g.OnAnswered = a.Answered
	r.want(r.answer("user:alice", q, "yes"), dispatch.StartWaiting, "starting")
	if r.created() != 1 {
		t.Fatal("a run started while the gateway was stopping")
	}
	r.restart()
	r.a.Sweep()
	r.want(r.see("user:alice", q), dispatch.StartStarted, nil)
}

// A hold saved while the run is being made takes the run away again.
func TestAHoldDuringTheLaunchTakesTheRunAway(t *testing.T) {
	r := newAnswerRig(t, withAnswer)
	sid := r.start("user:alice")
	q := r.ask(sid, "go?")
	r.finish(sid)
	bob := r.person("user:bob")
	r.onCreate = func() {
		if _, err := r.g.HoldTriggers(context.Background(), bob, asker, "stop", 1, ""); err != nil {
			t.Error(err)
		}
	}
	r.want(r.answer("user:alice", q, "yes"), dispatch.StartNotStarted, "held")
	if len(r.api.Manifests) != 1 {
		t.Fatalf("the held run is still there: %d", len(r.api.Manifests))
	}
}

// A catalog that is away is not "not a member": the start waits and is tried again. So does one over the person's rate.
func TestAStartWaitsForTheCatalogAndTheRate(t *testing.T) {
	r := newAnswerRig(t, withAnswer)
	sid := r.start("user:alice")
	q := r.ask(sid, "go?")
	r.answer("user:alice", q, "yes")
	r.finish(sid)
	r.dir.mu.Lock()
	r.dir.down = true
	r.dir.mu.Unlock()
	r.a.Sweep()
	row, _ := r.inbox.Get(context.Background(), q)
	r.want(row.Start.View(), dispatch.StartWaiting, "groups-unknown")
	r.dir.mu.Lock()
	r.dir.down = false
	r.dir.mu.Unlock()
	for r.g.StartRate("user:alice") == nil {
	}
	r.a.Sweep()
	r.want(r.see("user:alice", q), dispatch.StartWaiting, "rate-limited")
	if r.created() != 1 || r.rounds(r.task(sid)) != 0 {
		t.Fatal("started, or used a round")
	}
	r.advance(time.Minute)
	r.a.Sweep()
	r.want(r.see("user:alice", q), dispatch.StartStarted, nil)
}

// Someone outside the group sees nothing, cannot answer and starts nothing. The asker who has left the group may still answer what they
// asked for (as today), and that starts nothing either.
func TestSomeoneOutsideTheGroupNeitherAnswersNorStarts(t *testing.T) {
	r := newAnswerRig(t, withAnswer)
	sid := r.start("user:alice")
	q := r.ask(sid, "go?")
	r.finish(sid)
	eve := r.person("user:eve")
	var ie *dispatch.InboxError
	if _, err := r.g.HumanAnswer(context.Background(), eve, q, "yes", ""); !errors.As(err, &ie) || ie.Rule != "HR-UNKNOWN" {
		t.Fatalf("eve answered: %v", err)
	}
	if _, err := r.g.HumanRequestFor(context.Background(), eve, q, ""); !errors.As(err, &ie) || ie.Status != 404 {
		t.Fatalf("eve sees it: %v", err)
	}
	r.dir.set("user:alice", false)
	r.want(r.answer("user:alice", q, "yes"), dispatch.StartNotStarted, "not-allowed")
	if r.created() != 1 {
		t.Fatal("a run started")
	}
}

// Without the trigger nothing changes: the question has its session's deadline and no `start`, and its answer starts nothing.
func TestADefinitionWithoutTheTriggerBehavesAsBefore(t *testing.T) {
	r := newAnswerRig(t, "")
	sid := r.start("user:alice")
	out := r.call(sid, "human.request", map[string]any{"question": "go?"})
	s := r.store.Get(sid)
	if out["expires_at"] != dispatch.PyIso(s.ExpiresAt) || out["hint"] != "Not answered yet. Read the answer with human.request.get whenever you choose; this call does not wait." {
		t.Fatalf("asked: %v", out)
	}
	q := out["request"].(string)
	list, err := r.g.HumanRequests(context.Background(), r.person("user:alice"), "")
	if err != nil || len(list) != 1 || len(list[0]) != 15 {
		t.Fatalf("listed: %v %v", list, err)
	}
	ans, err := r.g.HumanAnswer(context.Background(), r.person("user:alice"), q, "yes", "")
	if _, has := ans["start"]; err != nil || has {
		t.Fatalf("answered: %v %v", ans, err)
	}
	q2 := r.ask(sid, "again?")
	r.advance(time.Hour)
	if _, err := r.g.HumanAnswer(context.Background(), r.person("user:alice"), q2, "yes", ""); err == nil || err.Error() != "this request expired with its session" {
		t.Fatalf("after the session: %v", err)
	}
	r.a.Sweep()
	if r.created() != 1 || r.ledger(sid) != nil {
		t.Fatal("something started")
	}
}

// What does not fit a run's 4 KiB: the questions are cut first, then an agent that can read them is told to, and the answer is never cut.
func TestAnswersThatDoNotFitTheRunsInput(t *testing.T) {
	long := strings.Repeat("a", dispatch.MaxAnswer)
	t.Run("the questions are cut", func(t *testing.T) {
		r := newAnswerRig(t, withAnswer)
		sid := r.start("user:alice")
		q := r.ask(sid, strings.Repeat("q", dispatch.MaxQuestion))
		r.finish(sid)
		r.want(r.answer("user:alice", q, strings.Repeat("a", 1000)), dispatch.StartStarted, nil)
		if p := r.inputs[1]["prompt"].(string); !strings.Contains(p, " [cut]\"") || !strings.Contains(p, strings.Repeat("a", 1000)) {
			t.Fatalf("given %s", p)
		}
	})
	t.Run("the answers are left to human.request.get", func(t *testing.T) {
		r := newAnswerRig(t, withAnswer)
		sid := r.start("user:alice")
		q := r.ask(sid, "go?")
		r.finish(sid)
		r.want(r.answer("user:alice", q, long), dispatch.StartStarted, nil)
		if p := r.inputs[1]["prompt"].(string); !strings.Contains(p, "Read them with human.request.get: "+q+" (reply from user:alice). A reply is only") {
			t.Fatalf("given %s", p)
		}
	})
	t.Run("an original input that leaves no room", func(t *testing.T) {
		r := newAnswerRig(t, withAnswer)
		out, err := r.g.RunAgent(context.Background(), r.person("user:alice"), asker, strings.Repeat("\"", 1300), "", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		sid := out["session"].(string)
		q := r.ask(sid, "go?")
		r.finish(sid)
		r.want(r.answer("user:alice", q, "yes"), dispatch.StartNotStarted, "input-too-large")
		if r.created() != 1 || r.rounds(r.task(sid)) != 0 {
			t.Fatal("started, or used a round")
		}
	})
}
