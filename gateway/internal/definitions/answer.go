package definitions

// The `answer` trigger (I-121): a person's answer to an agent's question starts the agent's next run. Only the Go gateway has it.
//
// agent-definition.schema.json is a byte copy of the schema the pinned Clearance release publishes, and the generators and CI hold it to
// that, so the form is not added there: it is added here, to the schema as this validator reads it. The forms kept from the copy are the
// ones that name their type (`const`). A form that takes any type Clearance does not know (its releases from v0.73.0 have one) is left
// out, so a misspelled trigger type is refused here even when Clearance passes it through.

import (
	"fmt"
	"regexp"
	"time"
)

// Defaults and limits of the answer trigger.
const (
	DefaultKeepFor   = 72 * time.Hour
	MaxKeepFor       = 7 * 24 * time.Hour
	DefaultMaxRounds = 10
	MaxMaxRounds     = 20
)

const answerSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["type"],
  "description": "A person's answer to human.request starts the agent's next run in the same task. Only for task agents that have human.request. keepFor (at most 7d, default 72h) is how long a question can be answered; maxRounds is how many runs answers may start in one task.",
  "properties": {
    "type": {"const": "answer"},
    "keepFor": {"type": "string", "pattern": "^[0-9]+[mhd]$"},
    "maxRounds": {"type": "integer", "minimum": 1, "maximum": 20}
  }
}`

// withAnswerTrigger adds the answer form to the triggers of the definition schema.
func withAnswerTrigger(root *OMap) {
	form, err := DecodeJSON([]byte(answerSchema))
	if err != nil {
		panic("the answer trigger's schema does not parse: " + err.Error())
	}
	items := root.M["properties"].(*OMap).M["triggers"].(*OMap).M["items"].(*OMap)
	var forms []any
	for _, f := range items.M["oneOf"].([]any) {
		props, _ := f.(*OMap).M["properties"].(*OMap)
		if props == nil {
			continue
		}
		typ, _ := props.M["type"].(*OMap)
		if typ == nil || typ.M["const"] == nil || typ.M["const"] == "answer" {
			continue
		}
		forms = append(forms, f)
	}
	items.M["oneOf"] = append(forms, form)
}

var keepForRe = regexp.MustCompile(`^([0-9]{1,6})([mhd])$`)

// answerTrigger reads the trigger's fields (nil: left out) and checks what the schema cannot: that keepFor is more than nothing and at
// most MaxKeepFor.
func answerTrigger(keepFor *string, maxRounds *int) (Trigger, error) {
	t := Trigger{Type: "answer", KeepFor: DefaultKeepFor, MaxRounds: DefaultMaxRounds}
	if keepFor != nil {
		m := keepForRe.FindStringSubmatch(*keepFor)
		if m == nil {
			return t, fmt.Errorf("keepFor is a number of minutes, hours or days (30m, 72h, 7d) of at most 7d")
		}
		n := 0
		for _, c := range m[1] {
			n = n*10 + int(c-'0')
		}
		unit := map[string]time.Duration{"m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}[m[2]]
		if n < 1 || n > int(MaxKeepFor/unit) { // before the multiplication, which can overflow into the range
			return t, fmt.Errorf("keepFor is more than 0 and at most 7d")
		}
		t.KeepFor = time.Duration(n) * unit
	}
	if maxRounds != nil {
		t.MaxRounds = *maxRounds
	}
	if t.MaxRounds < 1 || t.MaxRounds > MaxMaxRounds {
		return t, fmt.Errorf("maxRounds is 1 to %d", MaxMaxRounds)
	}
	return t, nil
}

// checkAnswerTrigger refuses what the schema lets through: an answer trigger on an agent that is not a task agent with human.request, a
// second one, and a keepFor out of bounds (build drops a trigger it cannot read, so the document is read again here to say why).
func checkAnswerTrigger(doc *OMap, def *Definition) error {
	list, _ := doc.M["triggers"].([]any)
	seen := false
	for i, x := range list {
		o, ok := x.(*OMap)
		if !ok || o.M["type"] != "answer" {
			continue
		}
		refuse := func(field, msg string) error {
			path := fmt.Sprintf("triggers/%d%s", i, field)
			return &DefinitionError{Msg: fmt.Sprintf("%s: %s: %s", def.Name, path, msg), Path: path}
		}
		if seen {
			return refuse("", "an agent has at most one answer trigger")
		}
		seen = true
		if def.Kind != "task" {
			return refuse("", "an answer trigger is only for an agent of kind task")
		}
		asks := false
		for _, t := range def.Limits.Tools {
			asks = asks || t == "human.request"
		}
		if !asks {
			return refuse("", "an answer trigger is only for an agent that has the tool human.request")
		}
		if k, ok := o.M["keepFor"].(string); ok {
			if _, err := answerTrigger(&k, nil); err != nil {
				return refuse("/keepFor", err.Error())
			}
		}
	}
	return nil
}

// AnswerTrigger is the definition's answer trigger, or nil.
func (d *Definition) AnswerTrigger() *Trigger {
	if d == nil || d.Kind != "task" {
		return nil
	}
	for i := range d.Triggers {
		if d.Triggers[i].Type == "answer" {
			return &d.Triggers[i]
		}
	}
	return nil
}
