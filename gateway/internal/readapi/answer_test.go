package readapi

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jfillman/autopilot/gateway/internal/definitions"
	"github.com/jfillman/autopilot/gateway/internal/dispatch"
	"github.com/jfillman/autopilot/gateway/internal/pgstate"
	"github.com/jfillman/autopilot/gateway/internal/tools"
)

// GET /v1/agents returns an answer trigger as the definition writes it: keepFor and maxRounds unchanged, nothing filled in.
func TestAnAgentsAnswerTriggerIsReturnedUnchanged(t *testing.T) {
	raw, err := os.ReadFile("../../../agents/parachute.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for triggers, want := range map[string]string{
		"[{type: manual}, {type: answer, keepFor: 48h, maxRounds: 5}]": `[{"type":"manual"},{"type":"answer","keepFor":"48h","maxRounds":5}]`,
		"[{type: answer}]": `[{"type":"answer"}]`,
	} {
		dir := t.TempDir()
		doc := strings.Replace(string(raw), "triggers: [ { type: manual } ]", "triggers: "+triggers, 1)
		if err := os.WriteFile(dir+"/parachute.yaml", []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		defs, err := definitions.LoadDir(dir, tools.Default())
		if err != nil {
			t.Fatal(err)
		}
		api, err := New(&API{Access: accessWith(mapDir{}, mapOwn{}), Store: &captureStore{}, Defs: definitions.NewSet(defs)})
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			Items []struct {
				Triggers any `json:"triggers"`
			} `json:"items"`
		}
		rec := get(api, "/v1/agents", "alice")
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Items) != 1 {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		var w any
		_ = json.Unmarshal([]byte(want), &w)
		if !reflect.DeepEqual(out.Items[0].Triggers, w) {
			t.Fatalf("triggers: %v, want %s", out.Items[0].Triggers, want)
		}
	}
}

// The inbox list carries `start` for the people who may answer; a notifier, who reads every team's questions, is not given the original input.
func TestTheInboxShowsTheOriginalInputToPeopleAndNotToANotifier(t *testing.T) {
	dsn, st := scratch(t)
	_ = dsn
	now := time.Now().UTC()
	read := now
	group := "group:default/team-a"
	if err := pgstate.NewInbox(st).Add(context.Background(), &dispatch.HumanRequest{ID: "h-000000000001", TaskID: "t-1", Session: "s-1", Agent: "parachute", Owner: "user:bob",
		Group: &group, Question: "go?", CreatedAt: now, ExpiresAt: now.Add(time.Hour), Status: "pending",
		Start: &dispatch.AnswerStart{Input: "the task", Round: 3, MaxRounds: 10, State: "on_answer", ReadAt: &read}}); err != nil {
		t.Fatal(err)
	}
	api := apiWith(t, &PgStore{Pool: st.Pool})
	api.Access.Notifiers = []string{"hangar-prod/app-x/*"}
	for token, input := range map[string]any{"alice": "the task", "other": nil} {
		var out struct {
			Items []struct {
				Start map[string]any `json:"start"`
			} `json:"items"`
		}
		rec := get(api, "/v1/human/requests", token)
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Items) != 1 {
			t.Fatalf("%s: %d %s", token, rec.Code, rec.Body)
		}
		s := out.Items[0].Start
		if s["input"] != input || s["round"] != 3.0 || s["max_rounds"] != 10.0 || s["state"] != "on_answer" || s["read_at"] != nil {
			t.Fatalf("%s is shown %v", token, s)
		}
	}
}
