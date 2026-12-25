//go:build darwin && cgo

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestLocalPython(t *testing.T) {
	path := pythonPath()
	if path == "" {
		t.Skip("Apple developer Python unavailable")
	}
	t.Setenv("PYTHONPATH", t.TempDir())
	for _, test := range []struct{ src, state, text string }{
		{"from statistics import mean\nimport math\nprint(mean([math.sqrt(4),6]))", "completed", "4.0"},
		{"print('Hello, 世界')", "completed", "Hello, 世界"},
		{"print(1/0)", "failed", "ZeroDivisionError on line 1"},
		{"import os", "failed", "ImportError"},
		{"open('file')", "failed", "NameError"},
		{"print('x'*20000)", "truncated", "xxx"},
		{"print('界'*6000)", "truncated", "界"},
		{"while True: pass", "limit", ""},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		result := runPython(ctx, path, test.src)
		cancel()
		if result.State != test.state || !strings.Contains(result.Output, test.text) || len(result.Output) > 16<<10 || !utf8.ValidString(result.Output) {
			t.Error(test.src, result.State, len(result.Output), result.Output[:min(len(result.Output), 120)])
		}
	}
}

func TestPythonStop(t *testing.T) {
	path := pythonPath()
	if path == "" {
		t.Skip("Apple developer Python unavailable")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	timer := time.AfterFunc(150*time.Millisecond, cancel)
	defer timer.Stop()
	if result := runPython(ctx, path, "while True: pass"); result.State != "cancelled" || result.Output != "" {
		t.Fatal(result)
	}
}

func TestPythonPrivateReview(t *testing.T) {
	if pythonPath() == "" {
		t.Skip("Apple developer Python unavailable")
	}
	s := chatFixture(t, "printf '%s' '```python\nprint(987*123)\n```'")
	ctx := t.Context()
	r := chatRequest(t, s, "codex", "compute")
	r.Tools = toolPolicy{Mode: "custom", Python: true}
	if err := s.saveTools(ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err := s.chat(ctx, r); err != nil {
		t.Fatal(err)
	}
	c := waitChat(t, s, "completed")
	if !c.PythonAvailable || !c.Tools.Python || !strings.Contains(trace(t, "stdin"), "Run Python") || len(c.latest().Activity) > 0 || s.python != nil {
		t.Fatal("unexpected execution or configuration")
	}
	a := &artifactRevision{artifactRef: artifactRef{Turn: c.latest().ID}, Language: "python", Source: "print(123)"}
	run := request{Action: "startPython", Thread: "main", Revision: a, Tools: r.Tools}
	if _, err := s.handle(ctx, run); err == nil {
		t.Fatal("modified code ran")
	}
	a.Source = "print(987*123)"
	wrong := run
	wrong.Thread = "other"
	if _, err := s.handle(ctx, wrong); err == nil {
		t.Fatal("cross-thread run")
	}
	token, err := s.handle(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	read := request{Action: "readPython", Thread: run.Thread, Token: token.(string)}
	if _, err := s.handle(ctx, request{Action: "readPython", Thread: "other", Token: read.Token}); err == nil {
		t.Fatal("cross-thread read")
	}
	for {
		data, err := s.handle(ctx, read)
		if err != nil {
			t.Fatal(err)
		}
		if data == nil {
			time.Sleep(15 * time.Millisecond)
			continue
		}
		result := data.(pythonResult)
		if result.State != "completed" || strings.TrimSpace(result.Output) != "121401" {
			t.Fatal(result)
		}
		break
	}
	if _, err := s.handle(ctx, read); err == nil {
		t.Fatal("output retained")
	}
	c, err = s.conversation(ctx, "main", 0)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(c)
	if len(c.latest().Activity) != 1 || c.latest().Activity[0].Kind != "python-completed" || strings.Contains(string(data), "121401") || strings.Contains(s.respond(`{"Action":"snapshot","Thread":"main"}`), "python-completed") {
		t.Fatal("wrong local activity or output leaked", string(data))
	}
	if err := s.saveTools(ctx, request{Thread: "main", Client: "codex", PreviousTools: r.Tools}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.handle(ctx, run); !errors.Is(err, toolsChanged) {
		t.Fatal("stale grant", err)
	}
}

// Verify the OS policy independently of the additional import restrictions.
func TestPythonSandboxBoundary(t *testing.T) {
	path := pythonPath()
	if path == "" {
		t.Skip("Apple developer Python unavailable")
	}
	root := strings.TrimSuffix(path, "/Resources/Python.app/Contents/MacOS/Python")
	const check = `import os, socket, subprocess
assert not os.environ
for operation in [lambda: open('/etc/hosts'), lambda: open('forbidden','w'), lambda: subprocess.run(['/bin/echo','test']), lambda: socket.create_connection(('127.0.0.1', 1), timeout=1)]:
    try:
        operation()
    except PermissionError:
        continue
    raise AssertionError('sandbox operation was not blocked')
print('ok')`
	cmd := exec.CommandContext(t.Context(), "/usr/bin/sandbox-exec", "-D", "PY="+path, "-D", "ROOT="+root, "-p", pythonSandbox, path, "-ISBuX", "utf8", "-c", check)
	cmd.Dir, cmd.Env = t.TempDir(), []string{}
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "ok\n" {
		t.Fatal(string(out), err)
	}
}
