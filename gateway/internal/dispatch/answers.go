package dispatch

// An answer that starts the agent's next run (I-121), the gateway's side: which questions are armed, what is kept with them, who read
// which answer, and what a person is shown. Deciding and starting is triggers.AnswerStarter's.
//
// A question is armed when the live definition of the agent that asks has an `answer` trigger and the session is a person's run of it: top
// level, with a run and a known input. It is then kept for keepFor instead of until its session's deadline, and it carries the original
// input. A child of another run is not armed (a new top-level run would leave its parent's budget and tree), nor is a session a person
// opened from their own MCP client (there is no run to start again). Anything else behaves as before.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jfillman/autopilot/gateway/internal/session"
)

// The states of AnswerStart.
const (
	StartOnAnswer   = "on_answer"   // not answered yet: answering starts a run
	StartWaiting    = "waiting"     // answered; Reason says what the start waits for, and the sweep tries again
	StartStarting   = "starting"    // claimed: the run is being opened and launched
	StartStarted    = "started"     // Session and Run are the new run
	StartNotStarted = "not_started" // final; Reason says why
)

// AnswerStart is a question's part in starting the agent's next run, kept with the question and shown as `start`.
type AnswerStart struct {
	Input     string     `json:"input"` // the task's original input, unchanged
	Round     int        `json:"round"` // the round an answer starts (as of asking until it is claimed)
	MaxRounds int        `json:"max_rounds"`
	State     string     `json:"state"`
	Reason    string     `json:"reason,omitempty"`
	Message   string     `json:"message,omitempty"`
	Session   string     `json:"session,omitempty"` // the new run's session
	Run       string     `json:"run,omitempty"`
	ReadAt    *time.Time `json:"read_at,omitempty"` // when the run that asked read this answer
}

// Final is whether nothing more will be decided.
func (a *AnswerStart) Final() bool { return a.State == StartStarted || a.State == StartNotStarted }

func answerStartFrom(v any) (*AnswerStart, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	a := &AnswerStart{}
	if err := json.Unmarshal(raw, a); err != nil {
		return nil, fmt.Errorf("a stored request's start does not parse: %w", err)
	}
	return a, nil
}

// View is what a person who may answer the question is shown: every key, null when it has no value.
func (a *AnswerStart) View() map[string]any {
	return map[string]any{"input": a.Input, "round": a.Round, "max_rounds": a.MaxRounds, "state": a.State, "reason": nilIfEmpty(a.Reason),
		"message": nilIfEmpty(a.Message), "session": nilIfEmpty(a.Session), "run": nilIfEmpty(a.Run)}
}

// StartStatus is a change of state: what a start waits for, or how it was decided.
type StartStatus struct{ State, Reason, Message, Session, Run string }

// StartDecision is a final decision, written to the trigger ledger and to the questions in one transaction.
type StartDecision struct {
	Agent, Key, Asking string
	Ledger             string // the ledger's state
	StartStatus
	At time.Time
}

// StartClaim asks for the one run the answers of a session may start.
type StartClaim struct {
	Agent, Key, Asking, Task string
	Session                  string // the id the new session will have
	MaxRounds                int
	At                       time.Time
}

// AnswerStore keeps the starts. Only questions with a `start` are read or changed.
type AnswerStore interface {
	// Asked is every armed question of a session, oldest first.
	Asked(ctx context.Context, session string) ([]*HumanRequest, error)
	// Unstarted is every session with an armed question that may still lead to something: answered and not decided, or pending.
	Unstarted(ctx context.Context, now time.Time) ([]string, error)
	// Rounds is how many runs answers have started in each task.
	Rounds(ctx context.Context, tasks []string) (map[string]int, error)
	// Claim takes the ledger row of a session's answers, raises the task's round counter and writes the new session's id and round on the
	// questions, in one transaction. A session that was claimed before answers the id written then, whatever id is asked for, and raises
	// nothing. round 0: the counter is at MaxRounds, and nothing was written.
	Claim(ctx context.Context, c StartClaim) (session string, round int, err error)
	// Waiting writes what the start of a session's answered, undecided questions waits for.
	Waiting(ctx context.Context, session string, s StartStatus) error
	// Decide writes the decision. A question already decided keeps its decision.
	Decide(ctx context.Context, d StartDecision) error
	// Close closes the pending questions of a session that a person ended or froze.
	Close(ctx context.Context, session string, s StartStatus) error
	// Session is a stored session, for one that is older than the gateway remembers (nil: none).
	Session(ctx context.Context, id string) (*session.Session, error)
}

const frozenBy = "frozen by " // a person's freeze; the breaker's own reasons say something else

// SessionEnded is why the questions of a run a person stopped start nothing.
var SessionEnded = StartStatus{State: StartNotStarted, Reason: "session-ended", Message: "A person ended or froze the run that asked, so its questions are closed and no run starts."}

func errQuestionClosed() error {
	return &InboxError{"HR-CLOSED", "a person ended or froze the run that asked, so this question is closed", "Start the agent yourself if you still want it to continue.", 410}
}

// LockStart serializes what changes the armed questions of one session: an answer, a read by the run that asked, a close and the start.
func (g *Gateway) LockStart(askingSession string) func() { return g.answers.lock(askingSession) }

// armStart is the start of a question this session asks now and how long the question is kept, or nil when it is not armed.
func (g *Gateway) armStart(ctx context.Context, s *session.Session) (*AnswerStart, time.Duration, error) {
	if g.Answers == nil {
		return nil, 0, nil
	}
	s.Lock()
	agent, task, top, hasRun := s.Agent, s.TaskID, s.ParentID == nil, s.Run != nil && *s.Run != ""
	prompt, _ := s.Input["prompt"].(string)
	if s.AnswerStart != nil {
		prompt = s.AnswerStart.Prompt
	}
	s.Unlock()
	d := g.def(agent) // the live definition: a Preflight candidate has none
	t := d.AnswerTrigger()
	if t == nil || d.IdentityType != "delegated" || d.RunsIn() != "cluster" || !top || !hasRun || prompt == "" {
		return nil, 0, nil
	}
	rounds, err := g.Answers.Rounds(ctx, []string{task})
	if err != nil {
		return nil, 0, err
	}
	a := &AnswerStart{Input: prompt, Round: rounds[task] + 1, MaxRounds: t.MaxRounds, State: StartOnAnswer}
	a.limit(rounds[task])
	return a, t.KeepFor, nil
}

// limit says ahead of the answer that the task has no round left.
func (a *AnswerStart) limit(rounds int) {
	if rounds >= a.MaxRounds {
		a.Round = a.MaxRounds
		a.Reason, a.Message = "round-limit", RoundLimitMessage(a.MaxRounds)
	}
}

// RoundLimitMessage is what a person is told at the limit.
func RoundLimitMessage(max int) string {
	return fmt.Sprintf("Answers have already started %d runs in this task, which is its limit. The answer is saved; start the agent yourself to continue.", max)
}

// readByAsker marks an answer as read by the run that asked, before it is handed over: a run that ends having read every answer needs no
// other one. A mark that cannot be saved is an error, and the answer is not given.
func (g *Gateway) readByAsker(ctx context.Context, r *HumanRequest) (*HumanRequest, error) {
	if r.Status != "answered" || r.Start.ReadAt != nil {
		return r, nil
	}
	defer g.LockStart(r.Session)()
	cur, err := g.Inbox.Get(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	if cur == nil || cur.Start == nil || cur.Status != "answered" || cur.Start.ReadAt != nil {
		return r, nil
	}
	now := g.Now()
	cur.Start.ReadAt = &now
	return cur, g.Inbox.Save(ctx, cur)
}

// closeQuestions closes the armed questions of a session a person has just ended or frozen. The session says so already (durably), so a
// failure here is logged: an answer is refused from the session's own state, and the sweep closes the questions.
func (g *Gateway) closeQuestions(ctx context.Context, sessionID string) {
	if g.Answers == nil {
		return
	}
	bctx, cancel := g.bg(ctx)
	defer cancel()
	unlock := g.LockStart(sessionID)
	asked, err := g.Answers.Asked(bctx, sessionID)
	if err == nil && len(asked) > 0 {
		err = g.Answers.Close(bctx, sessionID, SessionEnded)
	}
	unlock()
	if err != nil {
		g.Log.Warn("the questions of an ended session were not closed: the sweep does it", "session", sessionID, "err", err.Error())
	}
	if len(asked) > 0 && g.OnAnswered != nil {
		g.OnAnswered(bctx, sessionID) // answers already given are decided now
	}
}

// Asking is what a start needs to know of the session that asked.
type Asking struct {
	Live        bool // its run can still read answers
	PersonEnded bool // a person ended, closed or froze it
	// What the next session carries on: the questions asked in the task before this session's.
	Earlier []string
}

// AskingSession reads the session that asked, from the store when the gateway no longer remembers it.
func (g *Gateway) AskingSession(ctx context.Context, id string) (Asking, error) {
	s := g.Store.Get(id)
	if s == nil {
		var err error
		if s, err = g.Answers.Session(ctx, id); err != nil || s == nil {
			return Asking{}, err
		}
	}
	s.Lock()
	defer s.Unlock()
	a := Asking{Live: !s.Expired(g.Now())}
	if c := s.CloseReason; c != nil {
		a.PersonEnded = c.Control == session.CloseEnd || (c.Control == session.CloseOwner && strings.HasPrefix(c.By, "user:"))
	}
	if s.Tripped && s.TripReason != nil && strings.HasPrefix(*s.TripReason, frozenBy) {
		a.PersonEnded = true
	}
	if s.AnswerStart != nil {
		a.Earlier = append(a.Earlier, s.AnswerStart.Questions...)
	}
	return a, nil
}

// afterAnswer lets the starter act on a saved answer and is the question's start afterwards. The answer stands whatever happens here.
func (g *Gateway) afterAnswer(ctx context.Context, asking, id string) map[string]any {
	if g.OnAnswered != nil {
		g.OnAnswered(ctx, asking)
	}
	r, err := g.Inbox.Get(context.WithoutCancel(ctx), id)
	if err != nil || r == nil || r.Start == nil {
		return (&AnswerStart{State: StartWaiting, Reason: "starting", Message: "The answer is saved; whether a run starts could not be read yet."}).View()
	}
	if r.Start.State == StartOnAnswer { // the starter has not got to it
		r.Start.State, r.Start.Reason, r.Start.Message = StartWaiting, "starting", "The answer is saved and the next run is being started."
	}
	return r.Start.View()
}

// viewsWithStart is the questions as a person is shown them: an armed one has `start`, with the round counted now.
func (g *Gateway) viewsWithStart(ctx context.Context, now time.Time, rs []*HumanRequest) ([]map[string]any, error) {
	var tasks []string
	for _, r := range rs {
		if r.Start != nil && r.Start.State == StartOnAnswer {
			tasks = append(tasks, r.TaskID)
		}
	}
	var rounds map[string]int
	if len(tasks) > 0 && g.Answers != nil {
		var err error
		if rounds, err = g.Answers.Rounds(ctx, tasks); err != nil {
			return nil, err
		}
	}
	out := []map[string]any{}
	for _, r := range rs {
		v := r.View(now)
		if st := r.Start; st != nil {
			if st.State == StartOnAnswer {
				st.Round = rounds[r.TaskID] + 1
				st.limit(rounds[r.TaskID])
				if r.State(now) == "expired" {
					st.State, st.Reason, st.Message = StartNotStarted, "expired", "Nobody answered in time."
				}
			}
			v["start"] = st.View()
		}
		out = append(out, v)
	}
	return out, nil
}

// HumanRequestFor is one question, pending or not, for a person who may answer it: how the start went after an answer. Anything else is
// "no such request for you".
func (g *Gateway) HumanRequestFor(ctx context.Context, token, id, onBehalfOf string) (map[string]any, error) {
	person, _, err := g.Person(ctx, token, onBehalfOf)
	if err != nil {
		return nil, err
	}
	unknown := &InboxError{"HR-UNKNOWN", "no such request for you", "", 404}
	if g.Inbox == nil || !requestID.MatchString(id) {
		return nil, unknown
	}
	r, err := g.Inbox.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if r == nil || !MayAnswer(r, person, g.groupsOf(ctx, person)) {
		return nil, unknown
	}
	out, err := g.viewsWithStart(ctx, g.Now(), []*HumanRequest{r})
	if err != nil {
		return nil, err
	}
	return out[0], nil
}

// -- what the starter asks of the gateway -----------------------------------------------------------------------------------

// GroupsReader is a Directory that can say it could not tell, so a start waits for the catalog instead of being refused for an outage.
type GroupsReader interface {
	GroupsErr(ctx context.Context, principal string) (map[string]bool, error)
}

// MayStart is whether the person may run the agent now (the rule of RunAgent); an error is "could not tell".
func (g *Gateway) MayStart(ctx context.Context, person, agent string) (bool, error) {
	d := g.def(agent)
	if d == nil {
		return false, nil
	}
	if MayManage(person, d.Owner, nil, g.Admins) {
		return true, nil
	}
	if r, ok := g.Directory.(GroupsReader); ok {
		groups, err := r.GroupsErr(ctx, person)
		return err == nil && MayManage(person, d.Owner, groups, g.Admins), err
	}
	return MayManage(person, d.Owner, g.groupsOf(ctx, person), g.Admins), nil
}

// StartRate counts a start against the person's runs a minute.
func (g *Gateway) StartRate(person string) error { return g.rateLimited(person, "runs") }

// NewSessionID is an id for a session that is yet to be opened.
func (g *Gateway) NewSessionID() string { return g.Store.NewID() }

// AnswerInput is the input of the run an answer starts, and whether it fits an AgentRun.
func (g *Gateway) AnswerInput(agent, person, prompt string) (map[string]any, bool) {
	d := g.def(agent)
	if d == nil {
		return nil, false
	}
	in := personInput(d, person, prompt)
	// The launch adds the model the run uses, whichever of the listed ones the session may have: it must fit with any of them.
	for _, m := range listedModels(d) {
		if _, _, err := withModel(d, []string{m}, in); err != nil {
			return in, false
		}
	}
	return in, pyJSONLen(in) <= MaxInputChars
}

// OpenAnswered opens the session of the run an answer starts, as the person who answered, in the task of the session that asked and under
// the id written on the claim. A refusal is a *ControlError.
func (g *Gateway) OpenAnswered(ctx context.Context, person, via, agent, task, id string, start *session.AnswerStart) error {
	d := g.def(agent)
	if d == nil {
		return &ControlError{"R003", "no such agent", "", 404}
	}
	_, err := g.openAs(ctx, person, via, agent, d, true, &answeredOpen{ID: id, Task: task, Start: start})
	return err
}
