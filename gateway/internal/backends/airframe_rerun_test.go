package backends

import (
	"errors"
	"testing"

	"github.com/jfillman/autopilot/gateway/internal/core"
	"github.com/jfillman/autopilot/gateway/internal/definitions"
)

const envFile = `# glidepath/envs/dev.yaml - human-owned values for this environment.
envName: dev
env:
  - name: URL
    value: "http://myendpoint.io"
rollout:
  steps:
    - setWeight: 100
  strategy: canary
`

func plannedEnv(t *testing.T, text string) planFile {
	t.Helper()
	want, err := definitions.ParseYAML([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return planFile{path: "glidepath/envs/dev.yaml", content: text, value: want}
}

// I-122: apply runs again with the same spec after its PR merged. The file holds what the plan writes, lists of objects (env,
// rollout.steps) included, so there is nothing to write and no conflict: seen live on atc, 2026-12-15.
func TestApplyAgainOnItsOwnMergedFileWritesNothing(t *testing.T) {
	plan := plannedEnv(t, "envName: dev\nrollout:\n  strategy: canary\n  steps:\n  - setWeight: 100\nenv:\n- value: http://myendpoint.io\n  name: URL\n")
	out, err := mergeOnboardingFile("jfillman/atc", plan.path, envFile, plan)
	if err != nil || out != "" {
		t.Fatalf("out %q, err %v; want nothing to write", out, err)
	}
	if !sameFile(envFile, plan) {
		t.Fatal("sameFile: the same values in another layout are not the same file")
	}
}

// A list that really differs is still a person's value: a conflict that names the key.
func TestADifferentListIsStillAConflict(t *testing.T) {
	for _, text := range []string{
		"env:\n- name: URL\n  value: http://other\n",
		"env:\n- name: URL\n  value: http://myendpoint.io\n  extra: x\n",
		"env:\n- name: URL\n",
		"env: []\n",
	} {
		plan := plannedEnv(t, text)
		_, err := mergeOnboardingFile("jfillman/atc", plan.path, envFile, plan)
		var d *core.Denied
		if !errors.As(err, &d) || d.Rule != "APPLY-CONFLICT" {
			t.Errorf("%q: err %v, want APPLY-CONFLICT", text, err)
		}
		if sameFile(envFile, plan) {
			t.Errorf("%q: taken as the same file", text)
		}
	}
}
