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
	out, err := mergeOnboardingFile("jfillman/atc", plan.path, envFile, plan, nil)
	if err != nil || out != "" {
		t.Fatalf("out %q, err %v; want nothing to write", out, err)
	}
	if !sameFile(envFile, plan) {
		t.Fatal("sameFile: the same values in another layout are not the same file")
	}
}

// An env list merges by name (I-126, the Hangar architect's ruling): the four cases, one by one, with held given (as apply calls it).
func TestAnEnvListMergesByName(t *testing.T) {
	envOf := func(t *testing.T, out string) []any {
		t.Helper()
		m, err := definitions.ParseYAML([]byte(out))
		if err != nil {
			t.Fatal(err)
		}
		return definitions.Plain(m.M["env"]).([]any)
	}
	// 1. a name the plan adds is appended (atc: URL kept, APP_ENV and LOG_LEVEL added)
	t.Run("added", func(t *testing.T) {
		held := []string{}
		plan := plannedEnv(t, "env:\n- {name: APP_ENV, value: dev}\n- {name: LOG_LEVEL, value: debug}\n")
		out, err := mergeOnboardingFile("jfillman/atc", plan.path, envFile, plan, &held)
		if err != nil || len(held) != 0 {
			t.Fatalf("err %v held %v", err, held)
		}
		env := envOf(t, out)
		if len(env) != 3 || env[0].(map[string]any)["name"] != "URL" || env[1].(map[string]any)["name"] != "APP_ENV" || env[2].(map[string]any)["name"] != "LOG_LEVEL" {
			t.Fatalf("env %v", env)
		}
	})
	// 2. a name both hold with the same value is kept: nothing to write
	t.Run("same", func(t *testing.T) {
		held := []string{}
		plan := plannedEnv(t, "env:\n- {value: 'http://myendpoint.io', name: URL}\n")
		out, err := mergeOnboardingFile("jfillman/atc", plan.path, envFile, plan, &held)
		if err != nil || out != "" || len(held) != 0 {
			t.Fatalf("out %q err %v held %v", out, err, held)
		}
	})
	// 3. a name both hold with other values is kept as the file has it and held for a person; the rest still merges
	t.Run("different", func(t *testing.T) {
		for _, text := range []string{"env:\n- name: URL\n  value: http://other\n", "env:\n- name: URL\n  value: http://myendpoint.io\n  extra: x\n", "env:\n- name: URL\n"} {
			held := []string{}
			plan := plannedEnv(t, text+"- {name: NEW, value: x}\n")
			out, err := mergeOnboardingFile("jfillman/atc", plan.path, envFile, plan, &held)
			if err != nil || len(held) != 1 || held[0] != "env[URL]" {
				t.Fatalf("%q: err %v held %v", text, err, held)
			}
			env := envOf(t, out)
			if len(env) != 2 || env[0].(map[string]any)["value"] != "http://myendpoint.io" || env[1].(map[string]any)["name"] != "NEW" {
				t.Fatalf("%q: env %v", text, env)
			}
			// without held (a caller that does not report it) it is still a conflict
			if _, err := mergeOnboardingFile("jfillman/atc", plan.path, envFile, plan, nil); !isConflict(err) {
				t.Fatalf("%q: err %v, want APPLY-CONFLICT", text, err)
			}
		}
	})
	// 4. a name only the file holds stays: apply never removes
	t.Run("file only", func(t *testing.T) {
		held := []string{}
		plan := plannedEnv(t, "env: []\n")
		out, err := mergeOnboardingFile("jfillman/atc", plan.path, envFile, plan, &held)
		if err != nil || out != "" || len(held) != 0 {
			t.Fatalf("out %q err %v held %v", out, err, held)
		}
	})
}

func isConflict(err error) bool {
	var d *core.Denied
	return errors.As(err, &d) && d.Rule == "APPLY-CONFLICT"
}

// Only lists of mappings that each have a unique `name` merge by name: any other list (rollout.steps, a list with a repeated or
// missing name) is still compared whole, so a different one is a conflict.
func TestOtherListsAreStillComparedWhole(t *testing.T) {
	for _, text := range []string{
		"rollout:\n  steps:\n  - setWeight: 50\n",
		"env:\n- {name: A, value: x}\n- {name: A, value: y}\n",
		"env:\n- {value: x}\n",
		"env: [a]\n",
		"env:\n- {name: 5, value: x}\n",                                    // a name that is not a string
		"env:\n- {name: URL, value: http://myendpoint.io}\n- {value: x}\n", // only some items have a name
	} {
		held := []string{}
		plan := plannedEnv(t, text)
		_, err := mergeOnboardingFile("jfillman/atc", plan.path, envFile, plan, &held)
		if !isConflict(err) || len(held) != 0 {
			t.Errorf("%q: err %v held %v, want APPLY-CONFLICT", text, err, held)
		}
		if sameFile(envFile, plan) {
			t.Errorf("%q: taken as the same file", text)
		}
	}
}
