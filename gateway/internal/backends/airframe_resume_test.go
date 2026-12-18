package backends

import (
	"strings"
	"testing"
)

// I-126: airframe.plan without baseCicd plans against the app's cicd.yaml as its repository has it, so a file that already has
// the Flight environments and the release step leaves nothing for the cicd-flight step.
func TestAirframePlanWithoutABaseReadsTheAppsCicdYAML(t *testing.T) {
	gh := afGitHub()
	defer gh.Close()
	gh.SeedFiles("o/parachute", map[string]string{"cicd.yaml": "deploy:\n  environments:\n  - {name: dev, tier: ground}\n  - {name: staging, tier: flight, cluster: up-cluster}\n" +
		"pipelines:\n  ci:\n    trigger: {source: git, event: push, branch: main}\n    steps:\n    - {stage: build}\n    - {stage: deploy, env: dev}\n    - {stage: release, env: staging}\n"})
	e := newAFEnv(t, gh, nil, afDef([]string{"o/*"}, afProfile), allTools(), "T2", "s-1", true)
	out, err := e.call("airframe.plan", map[string]any{"spec": appSpec("a service")})
	if err != nil {
		t.Fatal(err)
	}
	m := out.(map[string]any)
	var ids []string
	for _, s := range anyList(m["steps"]) {
		ids = append(ids, obj(s)["id"].(string))
	}
	if strings.Contains(strings.Join(ids, ","), "cicd-flight") {
		t.Fatalf("planned against the scaffold: %v", ids)
	}
	if !strings.Contains(strings.Join(toStrings(anyList(m["assumptions"])), "\n"), "as it is on its default branch") {
		t.Fatalf("assumptions %v", m["assumptions"])
	}

	// a definition that may not read the app repository plans against the scaffold, and says so
	e2 := newAFEnv(t, gh, nil, afDef([]string{"o/gitops-tenants"}, afProfile), allTools(), "T2", "s-2", true)
	out, err = e2.call("airframe.plan", map[string]any{"spec": appSpec("a service")})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(toStrings(anyList(out.(map[string]any)["assumptions"])), "\n"), "no current cicd.yaml was given") {
		t.Fatalf("assumptions %v", out.(map[string]any)["assumptions"])
	}
}

func toStrings(l []any) []string {
	out := make([]string, 0, len(l))
	for _, x := range l {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

// The branch of a step in any session is exact: another app or step, or a hash that is not 8 lowercase hex, is not it.
func TestAnEarlierSessionsBranchIsMatchedExactly(t *testing.T) {
	rx := airframeStepBranch("atc", "app-repo")
	for b, want := range map[string]bool{
		"agent/airframe-atc-app-repo": true, "agent/airframe-atc-app-repo-0badc0de": true,
		"agent/airframe-atc-app-repo-0BADC0DE": false, "agent/airframe-atc-app-repo-0badc0de1": false, "agent/airframe-atc-app-repo-x": false,
		"agent/airframe-atc-x-app-repo-0badc0de": false, "agent/airframe-atcx-app-repo": false, "xagent/airframe-atc-app-repo": false,
		"agent/airframe-atc-app-repo-0badc0de\n": false,
	} {
		if rx.MatchString(b) != want {
			t.Errorf("%q: %v", b, !want)
		}
	}
	if airframeStepBranch("atc", "tenants").MatchString("agent/airframe-atc-tenants-app-repo-0badc0de") {
		t.Error("app atc-tenants's app-repo branch read as atc's tenants")
	}
}
