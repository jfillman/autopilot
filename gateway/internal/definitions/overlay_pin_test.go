package definitions_test

import (
	"regexp"
	"testing"
)

// The cases whose result Clearance's own schema (v0.72.0 on: profile sections it does not name pass unread, an `$id`; v0.73.0 on: trigger
// types it does not know pass) would change, each held to what the gateway decided with Clearance v0.64.0's schema. Both hold because
// of agent-definition.overlay.json: it closes the profile again, and its one list of trigger types closes the triggers, for Go and Python alike.
// The reasons are copied from testdata/definitions.json as v0.64.0 generated it; a change here is a change in what a pin may say.
var decidedAsAtV064 = []struct{ name, reason string }{
	{"unknown field in profile", "schema: gate-triage: profile: Additional properties are not allowed ('extra' was unexpected)"},
	{"unknown field in glidepath", "schema: gate-triage: profile/glidepath: Additional properties are not allowed ('extra' was unexpected)"},
	{"unknown field in airframe", "schema: gate-triage: profile/airframe: Additional properties are not allowed ('extra' was unexpected)"},
	{"glidepath.apps: uppercase", "schema: gate-triage: profile/glidepath/apps/0: 'Gate' does not match '^[a-z0-9*][a-z0-9*-]{0,62}$'"},
	{"glidepath.apps: 64 characters", "schema: gate-triage: profile/glidepath/apps/0: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' does not match '^[a-z0-9*][a-z0-9*-]{0,62}$'"},
	{"glidepath.apps: a duplicate", "schema: gate-triage: profile/glidepath/apps: ['a', 'a'] has non-unique elements"},
	{"glidepath.apps: empty", "schema: gate-triage: profile/glidepath/apps/0: '' does not match '^[a-z0-9*][a-z0-9*-]{0,62}$'"},
	{"glidepath.apps: a leading dash", "schema: gate-triage: profile/glidepath/apps/0: '-a' does not match '^[a-z0-9*][a-z0-9*-]{0,62}$'"},
	{"glidepath.apps: a trailing newline", "schema: gate-triage: profile/glidepath/apps/0: 'gate-api\\n' does not match '^[a-z0-9*][a-z0-9*-]{0,62}$'"},
	{"airframe.apps: uppercase", "schema: gate-triage: profile/airframe/apps/0: 'Gate' does not match '^[a-z0-9*][a-z0-9*-]{0,62}$'"},
	{"airframe.proposeFlight: a string", "schema: gate-triage: profile/airframe/proposeFlight: 'yes' is not of type 'boolean'"},
	{"airframe.proposeFlight: a number", "schema: gate-triage: profile/airframe/proposeFlight: 1 is not of type 'boolean'"},
	{"trigger: interval missing every", "schema: gate-triage: triggers/0: {'type': 'interval'} is not valid under any of the given schemas"},
	{"trigger: manual with an extra", "schema: gate-triage: triggers/0: {'type': 'manual', 'x': 1} is not valid under any of the given schemas"},
	{"trigger: unknown type", "schema: gate-triage: triggers/0: {'type': 'cron'} is not valid under any of the given schemas"},
	{"trigger: event without source", "schema: gate-triage: triggers/0: {'type': 'event', 'bindingKey': 'a'} is not valid under any of the given schemas"},
	{"trigger: two triggers one bad", "schema: gate-triage: triggers/1: {'type': 'cron'} is not valid under any of the given schemas"},
}

func TestProfileSectionsAndTriggersDecideAsAtClearanceV064(t *testing.T) {
	f := loadFile(t)
	by := map[string]pyCase{}
	for _, c := range f.Cases {
		by[c.Name] = c
	}
	for _, w := range decidedAsAtV064 {
		c, ok := by[w.name]
		if !ok {
			t.Errorf("%s: not in testdata/definitions.json", w.name)
			continue
		}
		reason := w.reason
		if msg := matches(t, decideGo(t, c), pyOutcome{Rejected: &reason}); msg != "" {
			t.Errorf("%s: %s", w.name, msg)
		}
	}
}

// wholeTrigger is a rejection of a whole trigger: no form of the closed list takes it.
var wholeTrigger = regexp.MustCompile(`^schema: [^:]+: triggers/[0-9]+: .* is not valid under any of the given schemas$`)

// Go and Python read one closed list of trigger types (the overlay's), so they may not differ on which trigger a definition may have. Every
// trigger case, and every case that either side refuses because no trigger form takes a trigger, is decided by Go exactly as Python decided
// it; the only differences a trigger case may carry are the ones that are not about the trigger's type or form (a pin's policy, a `$`
// before a final newline), and those are refused one field in, never as a whole trigger.
func TestGoAndPythonAgreeOnEveryTriggerCase(t *testing.T) {
	f := loadFile(t)
	compared := 0
	for _, c := range f.Cases {
		got := decideGo(t, c)
		whole := (c.Python.Rejected != nil && wholeTrigger.MatchString(*c.Python.Rejected)) || (got.Rejected != nil && wholeTrigger.MatchString(*got.Rejected))
		if c.Group != "triggers" && !whole {
			continue
		}
		compared++
		if c.Go == nil || whole {
			if c.Go != nil {
				t.Errorf("%s: a recorded Go-vs-Python difference on whether a trigger form takes the trigger: %s", c.Name, c.Why)
			}
			if msg := matches(t, got, c.Python); msg != "" {
				t.Errorf("%s: Go and Python disagree: %s", c.Name, msg)
			}
			continue
		}
		if c.Go.Rejected != nil && wholeTrigger.MatchString(*c.Go.Rejected) {
			t.Errorf("%s: Go refuses a whole trigger Python took (%s)", c.Name, c.Why)
		}
	}
	if compared < 30 {
		t.Fatalf("only %d trigger cases compared: the corpus lost them", compared)
	}
}
