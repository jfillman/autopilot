package definitions

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jfillman/autopilot/gateway/internal/tools"
)

func withTriggers(t *testing.T, agent, triggers string) (*Definition, error) {
	t.Helper()
	raw, err := os.ReadFile("../../../agents/" + agent + ".yaml")
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(string(raw), "\ntriggers:") // the last key, in every definition that has one
	if i < 0 {
		i = len(raw)
	}
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/"+agent+".yaml", []byte(string(raw)[:i]+"\ntriggers: "+triggers+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	defs, err := LoadDir(dir, tools.Default())
	return defs[agent], err
}

// The answer trigger has two fields with defaults and limits, and is for a task agent that can ask. Everything else is refused, a misspelled
// type included.
func TestTheAnswerTrigger(t *testing.T) {
	for _, c := range []struct {
		triggers string
		keep     time.Duration
		rounds   int
	}{
		{"[{type: manual}, {type: answer}]", 72 * time.Hour, 10},
		{"[{type: answer, keepFor: 7d, maxRounds: 20}]", 7 * 24 * time.Hour, 20},
		{"[{type: answer, keepFor: 168h}]", 7 * 24 * time.Hour, 10},
		{"[{type: answer, keepFor: 30m, maxRounds: 1}]", 30 * time.Minute, 1},
	} {
		d, err := withTriggers(t, "parachute", c.triggers)
		if err != nil {
			t.Errorf("%s: %v", c.triggers, err)
			continue
		}
		if tr := d.AnswerTrigger(); tr == nil || tr.KeepFor != c.keep || tr.MaxRounds != c.rounds {
			t.Errorf("%s: %+v", c.triggers, tr)
		}
	}
	if d, err := withTriggers(t, "parachute", "[{type: manual}]"); err != nil || d.AnswerTrigger() != nil {
		t.Errorf("without the trigger: %v", err)
	}
	for _, c := range []struct{ agent, triggers, says string }{
		{"parachute", "[{type: answer, keepFor: 8d}]", "at most 7d"},
		{"parachute", "[{type: answer, keepFor: 169h}]", "at most 7d"},
		{"parachute", "[{type: answer, keepFor: 213504d}]", "at most 7d"}, // overflows a duration to 25 minutes
		{"parachute", "[{type: answer, keepFor: 0h}]", "more than 0"},
		{"parachute", "[{type: answer, keepFor: 99999999999999999999d}]", "at most 7d"},
		{"parachute", "[{type: answer, keepFor: 72}]", "triggers/0"},
		{"parachute", "[{type: answer, keepFor: 3w}]", "triggers/0"},
		{"parachute", "[{type: answer, maxRounds: 0}]", "triggers/0"},
		{"parachute", "[{type: answer, maxRounds: 21}]", "triggers/0"},
		{"parachute", "[{type: answer, maxRounds: 2.5}]", "triggers/0"},
		{"parachute", "[{type: answer, rounds: 3}]", "triggers/0"},
		{"parachute", "[{type: answer, every: 24h}]", "triggers/0"},
		{"parachute", "[{type: anwser}]", "triggers/0"},
		{"parachute", "[{type: Answer}]", "triggers/0"},
		{"parachute", "[{type: answer}, {type: answer, maxRounds: 3}]", "at most one"},
		{"triage-agent", "[{type: answer}]", "only for an agent of kind task"},
		{"researcher", "[{type: answer}]", "has the tool human.request"},
	} {
		if _, err := withTriggers(t, c.agent, c.triggers); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s %s: %v, want %q", c.agent, c.triggers, err, c.says)
		}
	}
}

// A later release of Clearance publishes a schema that takes any trigger type it does not know. When that copy is taken, this gateway still
// refuses a misspelled type, and `answer` matches its own form alone.
func TestAnOpenTriggerFormInTheCopiedSchemaDoesNotOpenThisOne(t *testing.T) {
	root, err := DecodeJSON([]byte(`{"properties": {"triggers": {"items": {"oneOf": [
		{"type": "object", "properties": {"type": {"const": "manual"}}, "additionalProperties": false},
		{"type": "object", "properties": {"type": {"type": "string", "pattern": "^[a-z]+$"}}, "required": ["type"]}]}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	withAnswerTrigger(root.(*OMap))
	for typ, ok := range map[string]bool{"manual": true, "answer": true, "anwser": false} {
		doc, _ := DecodeJSON([]byte(`{"triggers": [{"type": "` + typ + `"}]}`))
		c := &vctx{root: root.(*OMap)}
		if errs := c.errorsOf(doc, root.(*OMap)); (len(errs) == 0) != ok {
			t.Errorf("%s: %v", typ, errs)
		}
	}
}

// The schema the validator reads is Clearance's with the overlay: `$id` is an annotation, the profile is closed again and names
// Autopilot's sections after Clearance's, and the overlay may not add a section Clearance already names.
func TestSchemaHasTheOverlay(t *testing.T) {
	if theSchema.M["$id"] == nil {
		t.Fatal("the pinned Clearance schema has an $id; this test expects it")
	}
	profile := theSchema.M["properties"].(*OMap).M["profile"].(*OMap)
	if profile.M["additionalProperties"] != false {
		t.Fatalf("the profile is not closed: additionalProperties %v", profile.M["additionalProperties"])
	}
	keys := profile.M["properties"].(*OMap).Keys
	if n := len(keys); n < 2 || keys[n-2] != "glidepath" || keys[n-1] != "airframe" {
		t.Fatalf("the profile's sections are %v, want glidepath and airframe last", keys)
	}
	v, err := DecodeJSON(schemaJSON)
	if err != nil {
		t.Fatal(err)
	}
	root := v.(*OMap)
	withOverlay(root)
	defer func() {
		if recover() == nil {
			t.Fatal("an overlay that adds a section the schema already names did not panic")
		}
	}()
	withOverlay(root)
}
