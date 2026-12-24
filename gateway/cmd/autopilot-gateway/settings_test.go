package main

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func base(extra map[string]string) map[string]string {
	m := map[string]string{"GATEWAY_DSN": "postgres://x", "CLEARANCE_CORE_URL": "http://core:8080"}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func TestNewNameRead(t *testing.T) {
	c, err := configFromEnv(envOf(base(map[string]string{"AUTOPILOT_AGENTS_DIR": "/a", "AUTOPILOT_AUDIENCE": "aud", "AUTOPILOT_EXPIRE_SECONDS": "15", "AUTOPILOT_RESOURCE_URL": "https://r/mcp"})))
	if err != nil {
		t.Fatal(err)
	}
	if c.agentsDir != "/a" || c.audience != "aud" || c.expireEvery.Seconds() != 15 || c.resourceURL != "https://r/mcp" {
		t.Fatalf("new names not read: %+v", c)
	}
}

func TestRetiredNamesRefused(t *testing.T) {
	for old, nu := range retired {
		_, err := configFromEnv(envOf(base(map[string]string{old: "x"})))
		if err == nil || !strings.Contains(err.Error(), old+" -> "+nu) {
			t.Fatalf("%s: want a refusal naming %s, got %v", old, nu, err)
		}
	}
	if _, err := configFromEnv(envOf(base(map[string]string{"AUTOPILOT_AUDIENCE": "new"}))); err != nil {
		t.Fatalf("the new names are fine: %v", err)
	}
}

func TestCoreNamesAreNotRetired(t *testing.T) {
	for _, k := range []string{"CLEARANCE_CORE_URL", "CLEARANCE_CORE_TOKEN_FILE", "CLEARANCE_API_URL"} {
		if _, ok := retired[k]; ok {
			t.Fatalf("%s addresses the Clearance product and keeps its name", k)
		}
	}
}

func TestClientNamesKept(t *testing.T) {
	if _, err := configFromEnv(envOf(map[string]string{"GATEWAY_DSN": "x", "AUTOPILOT_CORE_URL": "http://core"})); err == nil || !strings.Contains(err.Error(), "CLEARANCE_CORE_URL is required") {
		t.Fatalf("CLEARANCE_CORE_URL is still the core's address: %v", err)
	}
}

func TestUnportedRefusedUnderBothNames(t *testing.T) {
	for _, k := range []string{"AUTOPILOT_EPHEMERAL", "CLEARANCE_EPHEMERAL"} {
		if _, err := configFromEnv(envOf(base(map[string]string{k: "1"}))); err == nil || !strings.Contains(err.Error(), k) {
			t.Fatalf("%s: %v", k, err)
		}
	}
}

func TestTheDecisionTimeoutIsConfigurableAndDefaultsToASecond(t *testing.T) {
	c, err := configFromEnv(envOf(base(nil)))
	if err != nil || c.coreTimeout != time.Second {
		t.Fatalf("%v %v", c, err)
	}
	c, err = configFromEnv(envOf(base(map[string]string{"CLEARANCE_CORE_TIMEOUT": "2.5"})))
	if err != nil || c.coreTimeout != 2500*time.Millisecond {
		t.Fatalf("%v %v", c, err)
	}
	for _, bad := range []string{"0", "0.001", "99", "x", "NaN"} {
		if _, err := configFromEnv(envOf(base(map[string]string{"CLEARANCE_CORE_TIMEOUT": bad}))); err == nil {
			t.Fatalf("%q was accepted", bad)
		}
	}
}

// R-10b: a run pod's token carries `autopilot`; the old `clearance` audience is no longer in the default (R-10e) and a
// cluster that still runs an older runtime image names it.
func TestRunAudiences(t *testing.T) {
	c, err := configFromEnv(envOf(base(nil)))
	if err != nil || !slices.Equal(c.runAudiences, []string{"autopilot"}) {
		t.Fatalf("%v %v", c, err)
	}
	c, err = configFromEnv(envOf(base(map[string]string{"AUTOPILOT_RUN_AUDIENCES": "autopilot, clearance,"})))
	if err != nil || !slices.Equal(c.runAudiences, []string{"autopilot", "clearance"}) {
		t.Fatalf("%v %v", c, err)
	}
	if _, err := configFromEnv(envOf(base(map[string]string{"AUTOPILOT_RUN_AUDIENCES": " , "}))); err == nil || !strings.Contains(err.Error(), "at least one audience") {
		t.Fatalf("%v", err)
	}
	// AUTOPILOT_AUDIENCE is Tower's foreign-token audience: it does not change what a run pod's token is checked for
	c, err = configFromEnv(envOf(base(map[string]string{"AUTOPILOT_AUDIENCE": "aud2"})))
	if err != nil || c.audience != "aud2" || !slices.Equal(c.runAudiences, []string{"autopilot"}) {
		t.Fatalf("%v %v", c, err)
	}
}

// A-9 S3: EVENTS_ENABLED and what it needs are carried; GLIDEPATH_API_URL only with it (glidepath's tools are a later slice);
// EVENTS_RABBITMQ_ENABLED is refused as the Python gateway refuses it; and the settings the triggers and the people's side read are
// the Python gateway's, with its checks.
func TestTheTriggerSettings(t *testing.T) {
	c, err := configFromEnv(envOf(base(nil)))
	if err != nil || c.eventsEnabled || c.schedulesEnabled || c.reconcileEvery != 300*time.Second || c.reconcileWindowHours != 24 || len(c.delegates) != 0 || len(c.admins) != 0 {
		t.Fatalf("%+v %v", c, err)
	}
	c, err = configFromEnv(envOf(base(map[string]string{"EVENTS_ENABLED": "1", "GLIDEPATH_API_URL": "https://glidepath-api.example", "SCHEDULES_ENABLED": "true",
		"RECONCILE_SECONDS": "60", "RECONCILE_WINDOW_HOURS": "48", "AUTOPILOT_DELEGATES": "hangar/tower/*, x/y", "AUTOPILOT_ADMINS": " user:root ,", "GLIDEPATH_TOKEN_FILE": "/t"})))
	if err != nil || !c.eventsEnabled || !c.schedulesEnabled || c.glidepathURL != "https://glidepath-api.example" || c.glidepathTokenFile != "/t" ||
		c.reconcileEvery != time.Minute || c.reconcileWindowHours != 48 || !slices.Equal(c.delegates, []string{"hangar/tower/*", "x/y"}) || !slices.Equal(c.admins, []string{"user:root"}) {
		t.Fatalf("%+v %v", c, err)
	}
	if c, err = configFromEnv(envOf(base(map[string]string{"EVENTS_ENABLED": "1", "GLIDEPATH_API_URL": "https://g", "RECONCILE_SECONDS": "0"}))); err != nil || c.reconcileEvery != 0 {
		t.Fatalf("the sweep is off with 0: %+v %v", c, err)
	}
	for name, env := range map[string]map[string]string{
		"events need the URL":              {"EVENTS_ENABLED": "1"},
		"the URL is http(s)":               {"EVENTS_ENABLED": "1", "GLIDEPATH_API_URL": "ftp://x"},
		"the URL alone is not carried":     {"GLIDEPATH_API_URL": "http://g"},
		"RabbitMQ is designed, not built":  {"EVENTS_ENABLED": "1", "GLIDEPATH_API_URL": "https://g", "EVENTS_RABBITMQ_ENABLED": "1"},
		"a flag is 0 or 1":                 {"EVENTS_ENABLED": "maybe"},
		"a schedules flag is 0 or 1":       {"SCHEDULES_ENABLED": "2"},
		"the sweep is at least 30 seconds": {"RECONCILE_SECONDS": "10"},
		"the sweep is a number":            {"RECONCILE_SECONDS": "x"},
		"the window is at most 744":        {"RECONCILE_WINDOW_HOURS": "745"},
		"the window is positive":           {"RECONCILE_WINDOW_HOURS": "0"},
		"the window is whole":              {"RECONCILE_WINDOW_HOURS": "1.5"},
		"the retired delegates name":       {"CLEARANCE_DELEGATES": "x"},
		"the retired admins name":          {"CLEARANCE_ADMINS": "x"},
	} {
		if _, err := configFromEnv(envOf(base(env))); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := configFromEnv(envOf(base(map[string]string{"EVENTS_ENABLED": "0", "GLIDEPATH_API_URL": "http://g"}))); err == nil {
		t.Error("the URL with events off is not carried")
	}
}

// A delegate is named by where it runs; the reconciliation window stays shorter than the ledger keeps its rows; glidepath-api is https
// unless plain http is asked for.
func TestDelegateGlobsWindowAndHTTPSettings(t *testing.T) {
	for _, bad := range []string{"*", "*/x", "tower*/backend", "hangar-prod/*/backend", "tower"} {
		if _, err := configFromEnv(envOf(base(map[string]string{"AUTOPILOT_DELEGATES": bad}))); err == nil {
			t.Errorf("delegate %q accepted", bad)
		}
	}
	if _, err := configFromEnv(envOf(base(map[string]string{"AUTOPILOT_DELEGATES": "hangar-prod/tower/*, tower/backend"}))); err != nil {
		t.Fatal(err)
	}
	if c, err := configFromEnv(envOf(base(map[string]string{"RECONCILE_WINDOW_HOURS": "696"}))); err != nil || c.reconcileWindowHours != 696 {
		t.Fatalf("%v %v", c, err)
	}
	for _, bad := range []string{"697", "744"} {
		if _, err := configFromEnv(envOf(base(map[string]string{"RECONCILE_WINDOW_HOURS": bad}))); err == nil || !strings.Contains(err.Error(), "696") {
			t.Errorf("%s: %v", bad, err)
		}
	}
	ev := map[string]string{"EVENTS_ENABLED": "1"}
	for url, ok := range map[string]bool{"https://glidepath-api.example": true, "http://127.0.0.1:8080": false, "http://[::1]:8080": false, "http://localhost:8080": false,
		"http://glidepath-api.local": false, "http://glidepath-api": false, "http://10.0.0.5": false} {
		env := map[string]string{"GLIDEPATH_API_URL": url}
		for k, v := range ev {
			env[k] = v
		}
		if _, err := configFromEnv(envOf(base(env))); (err == nil) != ok {
			t.Errorf("%s: %v", url, err)
		}
		env["GLIDEPATH_API_ALLOW_HTTP"] = "1"
		if _, err := configFromEnv(envOf(base(env))); err != nil {
			t.Errorf("%s with the opt-in: %v", url, err)
		}
	}
}

// The Python gateway refuses the Clearance core's own settings (CORE_ONLY: the evidence DSN, the gate's verifiers, the GitHub App, GitHub
// Actions callers), because a gateway configured with one would be running without something the operator asked for. The Go gateway did not
// know them and ignored them silently; it refuses them too, in serve and in the api (Python's api parses the same settings).
func TestTheClearanceCoresSettingsAreRefusedNotIgnored(t *testing.T) {
	if len(coreOnly) != 9 {
		t.Fatalf("Python's CORE_ONLY has nine names, this has %d", len(coreOnly))
	}
	for _, k := range coreOnly {
		_, err := configFromEnv(envOf(base(map[string]string{k: "x"})))
		if err == nil || !strings.Contains(err.Error(), k) || !strings.Contains(err.Error(), "Clearance core's settings") {
			t.Errorf("serve, %s: %v", k, err)
		}
		_, err = apiConfigFromEnv(envOf(map[string]string{"GATEWAY_API_DSN": "postgres://x", k: "x"}))
		if err == nil || !strings.Contains(err.Error(), k) {
			t.Errorf("api, %s: %v", k, err)
		}
	}
}

// CLEARANCE_API_URL is optional on a serve (a Preflight score reads the paths a run touched from clearance-api through it, with the caller's
// bearer token): https, or plain http only with CLEARANCE_API_ALLOW_HTTP.
func TestClearanceAPIURLIsOptionalAndHTTPSUnlessAllowed(t *testing.T) {
	c, err := configFromEnv(envOf(base(nil)))
	if err != nil || c.clearanceAPIURL != "" {
		t.Fatalf("%v %v", c, err)
	}
	if c, err = configFromEnv(envOf(base(map[string]string{"CLEARANCE_API_URL": "https://clearance-api.example"}))); err != nil || c.clearanceAPIURL != "https://clearance-api.example" || c.clearanceAPIAllowHTTP {
		t.Fatalf("%v %v", c, err)
	}
	const plain = "http://clearance-api.clearance-system.svc:8080"
	for name, env := range map[string]map[string]string{
		"plain http alone":       {"CLEARANCE_API_URL": plain},
		"plain http, flag off":   {"CLEARANCE_API_URL": plain, "CLEARANCE_API_ALLOW_HTTP": "0"},
		"plain http on loopback": {"CLEARANCE_API_URL": "http://127.0.0.1:8080"}, // nothing treats a host name as special
		"not a URL":              {"CLEARANCE_API_URL": "clearance-api:8080", "CLEARANCE_API_ALLOW_HTTP": "1"},
		"ftp":                    {"CLEARANCE_API_URL": "ftp://x", "CLEARANCE_API_ALLOW_HTTP": "1"},
	} {
		if _, err := configFromEnv(envOf(base(env))); err == nil || !strings.Contains(err.Error(), "CLEARANCE_API_URL must be an https URL") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if c, err = configFromEnv(envOf(base(map[string]string{"CLEARANCE_API_URL": plain, "CLEARANCE_API_ALLOW_HTTP": "1"}))); err != nil || c.clearanceAPIURL != plain || !c.clearanceAPIAllowHTTP {
		t.Fatalf("%v %v", c, err)
	}
	if _, err = configFromEnv(envOf(base(map[string]string{"CLEARANCE_API_URL": plain, "CLEARANCE_API_ALLOW_HTTP": "maybe"}))); err == nil || !strings.Contains(err.Error(), "CLEARANCE_API_ALLOW_HTTP must be 0 or 1") {
		t.Fatalf("%v", err)
	}
	// without a URL the flag is not read and not an error
	if _, err = configFromEnv(envOf(base(map[string]string{"CLEARANCE_API_ALLOW_HTTP": "1"}))); err != nil {
		t.Fatalf("%v", err)
	}
}

// #154 item 1: PREFLIGHT_KEEP_PER_AGENT is a whole number of at least 1, default 50; keeping every row is not offered.
func TestPreflightKeepPerAgentSetting(t *testing.T) {
	for _, c := range []struct {
		v    string
		want int
		bad  bool
	}{{"", 50, false}, {"1", 1, false}, {" 200 ", 200, false}, {"0", 0, true}, {"-3", 0, true}, {"many", 0, true}, {"2.5", 0, true}} {
		cfg, err := configFromEnv(envOf(base(map[string]string{"PREFLIGHT_KEEP_PER_AGENT": c.v})))
		if c.bad {
			if err == nil {
				t.Errorf("%q: accepted", c.v)
			}
			continue
		}
		if err != nil || cfg.preflightKeep != c.want {
			t.Errorf("%q: %+v %v", c.v, cfg, err)
		}
	}
}
