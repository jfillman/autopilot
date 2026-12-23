package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jfillman/autopilot/gateway/internal/definitions"
	"github.com/jfillman/autopilot/gateway/internal/dispatch"
	"github.com/jfillman/autopilot/gateway/internal/tools"
	"go.yaml.in/yaml/v3"
)

// A bundled definition sent as a candidate document (the YAML file as JSON, decoded as a request body is: json.Number) parses to the
// fingerprint of the definition the gateway loaded from agents/, so a score of the bundled file is the live definition's (I-127).
func TestABundledDefinitionSentAsACandidateHasTheLiveFingerprint(t *testing.T) {
	reg := tools.Default()
	dir := filepath.Join("..", "..", "..", "agents")
	bundled, err := definitions.LoadDir(dir, reg)
	if err != nil {
		t.Fatal(err)
	}
	parse := candidateParser(reg)
	n := 0
	for name, live := range bundled {
		raw, err := os.ReadFile(filepath.Join(dir, name+".yaml"))
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(map[string]any{"document": doc})
		d := json.NewDecoder(strings.NewReader(string(body)))
		d.UseNumber()
		var req map[string]any
		if err := d.Decode(&req); err != nil {
			t.Fatal(err)
		}
		cand, err := parse(req["document"])
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got, want := dispatch.Fingerprint(cand), dispatch.Fingerprint(live); got != want {
			t.Errorf("%s: the candidate's fingerprint %s is not the live definition's %s", name, got, want)
		}
		n++
	}
	if n < 5 {
		t.Fatalf("only %d bundled definitions", n)
	}
}

// The gateway loads preflight/cases at start (serve: a bad case stops it), so every case in the repository, the ones for agents whose
// definitions live elsewhere (gate-reader, gate-api's) included, must load with the Go loader as it does with Python's.
func TestEveryCaseInTheRepositoryLoads(t *testing.T) {
	cases, err := dispatch.LoadCases(filepath.Join("..", "..", "..", "preflight", "cases"))
	if err != nil {
		t.Fatal(err)
	}
	for agent, want := range map[string]int{"gate-reader": 2, "triage-agent": 2, "nightly-reviewer": 2} {
		if got := len(dispatch.CasesFor(cases, agent)); got != want {
			t.Errorf("%s: %d cases, want %d", agent, got, want)
		}
	}
}
