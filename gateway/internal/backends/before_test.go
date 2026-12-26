package backends

import (
	"errors"
	"strings"
	"testing"

	"github.com/jfillman/autopilot/gateway/internal/backends/fakes"
	"github.com/jfillman/autopilot/gateway/internal/core"
)

// The gateway checks that an agent worked from the current file: `before` is compared with the file at the commit the branch is
// built on, before anything is written.

const secretText = "canary-4711"

func withFiles(branch string, files ...map[string]any) map[string]any {
	a := prArgs(branch)
	list := []any{}
	for _, f := range files {
		list = append(list, f)
	}
	a["files"] = list
	return a
}

func fileArg(path string, before ...any) map[string]any {
	f := map[string]any{"path": path, "content": "new: " + secretText + "\n"}
	if len(before) > 0 {
		f["before"] = before[0]
	}
	return f
}

// quiet holds a refusal to its rule, a hint, and no word of a file's content.
func quiet(t *testing.T, err error, rule string) *core.Denied {
	t.Helper()
	den := refusedWith(t, err, rule)
	if den.Hint == "" || strings.Contains(den.Message+den.Hint, secretText) {
		t.Fatalf("a refusal has a hint and repeats no content: %q %q", den.Message, den.Hint)
	}
	return den
}

func TestAnAgentsYAMLOrJSONFileCarriesBefore(t *testing.T) {
	gh, e := gitHubWithBase(t, nil)
	for _, tool := range []string{"repo.pr.open", "repo.pr.open_upper"} {
		for _, p := range []string{"values.yaml", "a/values.yml", "a/b/x.json", "a/X.YAML", "x.Yml", "x.JSON"} {
			_, err := e.call(tool, withFiles("agent/t-1", fileArg(p)))
			den := quiet(t, err, "GH-BEFORE")
			if !strings.Contains(den.Hint, "repo.file.get") || !strings.Contains(den.Hint, "empty text") {
				t.Fatalf("the hint says how to get it right: %q", den.Hint)
			}
		}
		// what is sent as before is a text, for any type of file
		for _, bad := range []any{nil, 5, true, map[string]any{"a": 1}, []any{"x"}} {
			for _, p := range []string{"values.yaml", "src/app.py"} {
				_, err := e.call(tool, withFiles("agent/t-1", fileArg(p, bad)))
				quiet(t, err, "GH-BEFORE")
			}
		}
	}
	if n := len(gh.Calls()); n != 0 {
		t.Fatalf("%d requests went out", n)
	}
}

func TestAFileWithAnOpIsRefused(t *testing.T) {
	gh, e := gitHubWithBase(t, map[string]string{"values.yaml": "a: 1\n"})
	for _, tool := range []string{"repo.pr.open", "repo.pr.open_upper"} {
		for _, op := range []any{"merge-patch", "create", "replace", "", nil, 5} {
			for _, f := range []map[string]any{fileArg("values.yaml", "a: 1\n"), fileArg("src/app.py")} {
				f["op"] = op
				_, err := e.call(tool, withFiles("agent/t-1", f))
				if den := quiet(t, err, "GH-FILES"); !strings.Contains(den.Hint, "complete new content") {
					t.Fatalf("the hint says what to send: %q", den.Hint)
				}
			}
		}
	}
	if n := len(gh.Calls()); n != 0 {
		t.Fatalf("%d requests went out", n)
	}
}

func TestBeforeIsTheFileAtTheBaseCommit(t *testing.T) {
	now := "a: " + secretText + "\r\n# é\n"
	seed := map[string]string{"values.yaml": now, "deploy/dev/x.json": "{}\n", "empty.yaml": "", "src/app.py": "print(1)\n", "docs/readme.md": "r\n"}
	for _, c := range []struct {
		name  string
		files []map[string]any
		ok    bool
	}{
		{"the current file", []map[string]any{fileArg("values.yaml", now)}, true},
		{"the current file in a directory", []map[string]any{fileArg("deploy/dev/x.json", "{}\n")}, true},
		{"another content", []map[string]any{fileArg("values.yaml", "a: old "+secretText)}, false},
		{"another line end", []map[string]any{fileArg("values.yaml", strings.ReplaceAll(now, "\r\n", "\n"))}, false},
		{"no last line end", []map[string]any{fileArg("values.yaml", strings.TrimSuffix(now, "\n"))}, false},
		{"empty, a new file", []map[string]any{fileArg("new.yaml", "")}, true},
		{"empty, a new file in a new directory", []map[string]any{fileArg("n/e/w.yaml", "")}, true},
		{"empty, a new file in a directory", []map[string]any{fileArg("deploy/dev/new.yaml", "")}, true},
		{"empty, a file that is there", []map[string]any{fileArg("values.yaml", "")}, false},
		{"empty, a file that is there and is empty", []map[string]any{fileArg("empty.yaml", "")}, true},
		{"a text, a file that is empty", []map[string]any{fileArg("empty.yaml", secretText)}, false},
		{"a text, a file that is not there", []map[string]any{fileArg("new.yaml", secretText)}, false},
		{"a text, a file whose directory is not there", []map[string]any{fileArg("n/e/w.yaml", secretText)}, false},
		{"another type without before", []map[string]any{fileArg("src/app.py"), fileArg("src/new.py")}, true},
		{"another type, the current file", []map[string]any{fileArg("src/app.py", "print(1)\n")}, true},
		{"another type, another content", []map[string]any{fileArg("src/app.py", "print(2)\n")}, false},
		{"another type, a text for a file that is not there", []map[string]any{fileArg("src/new.py", secretText)}, false},
		{"several, all right", []map[string]any{fileArg("values.yaml", now), fileArg("deploy/dev/x.json", "{}\n"), fileArg("docs/readme.md")}, true},
		{"several, the last wrong", []map[string]any{fileArg("values.yaml", now), fileArg("docs/readme.md"), fileArg("deploy/dev/x.json", "{ }\n")}, false},
	} {
		for _, tool := range []string{"repo.pr.open", "repo.pr.open_upper"} {
			t.Run(tool+": "+c.name, func(t *testing.T) {
				gh, e := gitHubWithBase(t, seed)
				_, err := e.call(tool, withFiles("agent/t-1", c.files...))
				if c.ok {
					if err != nil || len(gh.PullRequests("o/gate-api")) != 1 {
						t.Fatalf("the pull request is opened: %v", err)
					}
					return
				}
				quiet(t, err, "GH-BEFORE")
				noWrites(t, gh)
			})
		}
	}
}

func TestAFileThatCannotBeReadIsNotWritten(t *testing.T) {
	file := func(kv ...any) map[string]any {
		m := map[string]any{"type": "file", "size": 5, "encoding": "base64", "content": "YTogMQo="} // "a: 1\n"
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	for _, before := range []string{"", "a: 1\n"} {
		for name, body := range map[string]any{
			"over 1 MiB, no content":    file("size", 2<<20, "encoding", "none", "content", ""),
			"over 1 MiB, empty content": file("size", 2<<20, "content", ""),
			"over 1 MiB":                file("size", 2<<20),
			"a part of the file":        file("size", 6),
			"no size":                   file("size", nil),
			"no content":                file("content", nil),
			"not base64":                file("content", "%%%"),
			"binary":                    file("size", 2, "content", "//4="),
		} {
			gh, e := gitHubWithBase(t, nil)
			gh.SeedAnswer("o/gate-api", "values.yaml", 200, body)
			_, err := e.call("repo.pr.open", withFiles("agent/t-1", fileArg("values.yaml", before)))
			if den := quiet(t, err, "GH-BEFORE"); !strings.Contains(den.Message, "cannot be compared") {
				t.Fatalf("%s: %q", name, den.Message)
			}
			noWrites(t, gh)
		}
		for _, status := range []int{401, 403, 429, 500, 503} {
			gh, e := gitHubWithBase(t, nil)
			gh.SeedAnswer("o/gate-api", "values.yaml", status, map[string]any{"message": "no"})
			_, err := e.call("repo.pr.open", withFiles("agent/t-1", fileArg("values.yaml", before)))
			var ge *GitHubError
			if !errors.As(err, &ge) {
				t.Fatalf("a %d is a failed call: %v", status, err)
			}
			noWrites(t, gh)
		}
		gh, e := gitHubWithBase(t, nil)
		gh.DropAfter = func(key string, _ int) bool { return strings.Contains(key, "/contents/") }
		if _, err := e.call("repo.pr.open", withFiles("agent/t-1", fileArg("values.yaml", before))); err == nil {
			t.Fatal("a read with no answer is a failed call")
		}
		noWrites(t, gh)
	}
}

// The read is the one the gateway makes of every path anyway, at the commit the new branch is built on: `before` adds no request.
func TestBeforeIsReadAtTheBaseCommitWithNoRequestOfItsOwn(t *testing.T) {
	requests := func(f map[string]any) (*fakes.GitHub, []string) {
		gh, e := gitHubWithBase(t, map[string]string{"deploy/dev/values.txt": "a: 1\n"})
		if _, err := e.call("repo.pr.open", withFiles("agent/t-1", f)); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range gh.Calls() {
			out = append(out, c.Method+" "+c.Target)
		}
		return gh, out
	}
	_, without := requests(fileArg("deploy/dev/values.txt"))
	gh, with := requests(fileArg("deploy/dev/values.txt", "a: 1\n"))
	if strings.Join(with, "\n") != strings.Join(without, "\n") {
		t.Fatalf("with before:\n%s\nwithout:\n%s", strings.Join(with, "\n"), strings.Join(without, "\n"))
	}
	if want := "GET /repos/o/gate-api/contents/deploy/dev/values.txt?ref=" + gh.Branch("o/gate-api", "main"); !strings.Contains(strings.Join(with, "\n"), want) {
		t.Fatalf("no %s in\n%s", want, strings.Join(with, "\n"))
	}
}

// A protected path is said to be one whether or not `before` came with it.
func TestAProtectedPathIsRefusedBeforeBeforeIsAskedFor(t *testing.T) {
	gh, e := gitHubWithBase(t, nil)
	_, err := e.call("repo.pr.open", withFiles("agent/t-1", fileArg(".github/workflows/x.yml")))
	refusedWith(t, err, "GH-PATH")
	if n := len(gh.Calls()); n != 0 {
		t.Fatalf("%d requests went out", n)
	}
}
