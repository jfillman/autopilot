package triggers

// agents/app-provisioner.yaml carries its AppSpec from one run to the next in its question: what the next run is given of it, with the
// shipped definition, and what it has to read with human.request.get.

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jfillman/autopilot/gateway/internal/definitions"
	"github.com/jfillman/autopilot/gateway/internal/dispatch"
	"github.com/jfillman/autopilot/gateway/internal/tools"
)

func TestTheProvisionersSpecReachesTheNextRunWholeOrByReading(t *testing.T) {
	defs, err := definitions.LoadDir("../../../agents", tools.Default())
	if err != nil {
		t.Fatal(err)
	}
	d := defs["app-provisioner"]
	trig := d.AnswerTrigger()
	if trig == nil || trig.KeepFor != 7*24*time.Hour || trig.MaxRounds != 15 {
		t.Fatalf("the answer trigger: %+v", trig)
	}
	if !slices.Contains(d.Limits.Tools, "human.request.get") {
		t.Fatal("the next run cannot read a question that was cut")
	}
	g, err := dispatch.New(defs, nil, nil, nil, tools.Default(), nil)
	if err != nil {
		t.Fatal(err)
	}
	a := &AnswerStarter{G: g}
	now, bob, said := time.Now(), "user:bob", "merged"
	ask := func(specChars int) string {
		const head = "merge https://example.test/pr/1, then answer. Merging it creates the app; next comes its repository. "
		spec := `{"app":"inventory-api","config":{"env":[`
		for len(spec) < specChars-30 {
			spec += `{"name":"A","value":"b"},`
		}
		return head + "SPEC: " + strings.TrimSuffix(spec, ",") + "]}}"
	}
	const request = "A python app called inventory-api with dev and prod, two env vars in each and a canary in both."
	for _, c := range []struct {
		name, input, question string
		whole                 bool // the spec is in the input; else the question is cut and has to be read
	}{
		{"a small spec", request, ask(600), true},
		{"a spec that fills the question", request, ask(dispatch.MaxQuestion - 110), false},
		{"a long request", strings.Repeat("y", 1200), ask(1200), false},
	} {
		if _, _, err := dispatch.CheckQuestion(c.question, nil); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		r := &dispatch.HumanRequest{ID: "h-0123456789ab", Question: c.question, Status: "answered", Answer: &said, AnsweredBy: &bob, AnsweredAt: &now, ExpiresAt: now.Add(time.Hour)}
		in, fits := a.prompt(d.Name, bob, c.input, []*dispatch.HumanRequest{r}, nil, trig.MaxRounds, trig.MaxRounds, now)
		if !fits {
			t.Fatalf("%s: the next run's input does not fit", c.name)
		}
		p := in["prompt"].(string)
		if !strings.HasPrefix(p, c.input) || !strings.Contains(p, "Reply from user:bob") {
			t.Fatalf("%s: not the original input and the reply: %s", c.name, p)
		}
		if got := strings.Contains(p, quote(c.question)); got != c.whole {
			t.Errorf("%s: the whole question is there: %v", c.name, got)
		}
		if !c.whole && (!strings.Contains(p, "[cut]") || !strings.Contains(p, r.ID) || !strings.Contains(p, "https://example.test/pr/1")) {
			t.Errorf("%s: a cut question names its pull request and its id: %s", c.name, p)
		}
	}
}
