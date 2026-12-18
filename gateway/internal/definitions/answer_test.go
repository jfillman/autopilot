package definitions

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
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
// refuses a misspelled type, and `answer` matches its own form alone. The overlay's list is what closes them: a type Clearance names that
// the list does not, a listed type with no form, a form added twice or of a type the list does not name, each panics.
func TestAnOpenTriggerFormInTheCopiedSchemaDoesNotOpenThisOne(t *testing.T) {
	const copied = `{"properties": {"triggers": {"items": {"oneOf": [
		{"type": "object", "properties": {"type": {"const": "manual"}}, "additionalProperties": false},
		{"type": "object", "properties": {"type": {"type": "string", "pattern": "^[a-z]+$"}}, "required": ["type"]}]}}}}`
	answer := `{"type": "object", "properties": {"type": {"const": "answer"}}, "additionalProperties": false}`
	layer := func(types, forms string) *OMap {
		root, err := DecodeJSON([]byte(copied))
		if err != nil {
			t.Fatal(err)
		}
		over, err := DecodeJSON([]byte(`{"types": ` + types + `, "forms": ` + forms + `}`))
		if err != nil {
			t.Fatal(err)
		}
		withTriggerTypes(root.(*OMap), over.(*OMap))
		return root.(*OMap)
	}
	root := layer(`["manual", "answer"]`, `[`+answer+`]`)
	for typ, ok := range map[string]bool{"manual": true, "answer": true, "anwser": false} {
		doc, _ := DecodeJSON([]byte(`{"triggers": [{"type": "` + typ + `"}]}`))
		c := &vctx{root: root}
		if errs := c.errorsOf(doc, root); (len(errs) == 0) != ok {
			t.Errorf("%s: %v", typ, errs)
		}
	}
	for _, c := range []struct{ types, forms, says string }{
		{`["answer"]`, `[` + answer + `]`, "does not list: manual"},
		{`["manual", "answer"]`, `[]`, "has no form: answer"},
		{`["manual"]`, `[` + answer + `]`, "does not list: answer"},
		{`["manual", "answer", "manual"]`, `[` + answer + `]`, "repeat one: manual"},
		{`["manual", "answer"]`, `[` + answer + `, ` + answer + `]`, "already has the trigger type answer"},
	} {
		func() {
			defer func() {
				if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), c.says) {
					t.Errorf("%s %s: %v, want a panic saying %q", c.types, c.forms, r, c.says)
				}
			}()
			layer(c.types, c.forms)
		}()
	}
}

// The trigger types the validator reads are exactly the overlay's list, each with its form.
func TestTheTriggerTypesAreTheOverlaysList(t *testing.T) {
	v, err := DecodeJSON(overlayJSON)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, x := range v.(*OMap).M["triggers"].(*OMap).M["types"].([]any) {
		want = append(want, x.(string))
	}
	seen := map[string]bool{}
	for _, f := range theSchema.M["properties"].(*OMap).M["triggers"].(*OMap).M["items"].(*OMap).M["oneOf"].([]any) {
		typ, ok := triggerType(f).(string)
		if !ok {
			t.Fatalf("a trigger form that names no one type: %v", Plain(f))
		}
		seen[typ] = true
	}
	if len(seen) != len(want) {
		t.Fatalf("the schema's trigger types are %v, the overlay's %v", seen, want)
	}
	for _, w := range want {
		if !seen[w] {
			t.Errorf("%s: listed in the overlay, no form in the schema", w)
		}
	}
	if !seen["answer"] {
		t.Error("the answer trigger is not in the list")
	}
}

// Go and Python read one trigger rule: the trigger forms this validator reads are, form for form and in order, the ones the Python reference
// validated the fixtures with (testdata/definitions.json trigger_forms, written by tools/gen_gateway_definitions.py from Python's layered
// schema).
func TestGoAndPythonReadTheSameTriggerForms(t *testing.T) {
	raw, err := os.ReadFile("testdata/definitions.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Forms []any `json:"trigger_forms"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(Plain(theSchema.M["properties"].(*OMap).M["triggers"].(*OMap).M["items"].(*OMap).M["oneOf"]))
	if err != nil {
		t.Fatal(err)
	}
	var got []any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if len(f.Forms) < 6 {
		t.Fatalf("the fixtures carry %d trigger forms: regenerate them (tools/gen_gateway_definitions.py)", len(f.Forms))
	}
	if !reflect.DeepEqual(got, f.Forms) {
		t.Fatalf("the trigger forms differ\n  go %v\npython %v", got, f.Forms)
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
