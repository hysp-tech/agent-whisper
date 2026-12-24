package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// These are fresh, one-shot clients, not connections to existing chats.
// Adapters own the command line; no field in a handoff or project config can
// supply a command, flag, working directory or path to an executable.
type adapter struct {
	args   []string
	unwrap func([]byte) (string, error)
}

var invalidReply = errors.New("Unexpected agent response. No draft saved.")

func runtimeFor(name string, readProject bool) (adapter, bool) {
	switch name {
	case "claude":
		tools := ""
		if readProject {
			tools = "Read,Glob,Grep"
		}
		return adapter{args: []string{
			"--print", "--safe-mode", "--restricted", "--strict-mcp-config", "--no-session-persistence",
			"--permission-mode", "dontAsk", "--tools", tools, "--output-format", "json",
		}, unwrap: claudeText}, true
	case "codex":
		if readProject {
			return adapter{}, false
		}
		return adapter{args: []string{
			"exec", "--ephemeral", "--ignore-user-config", "--ignore-rules", "--skip-git-repo-check",
			"--sandbox", "read-only", "--no-subagents", "--disable", "shell_tool", "--disable", "unified_exec",
			"--disable", "apps", "--disable", "hooks", "-c", `web_search="disabled"`, "--color", "never", "-",
		}, unwrap: func(b []byte) (string, error) { return string(b), nil }}, true
	}
	return adapter{}, false
}

var chatModel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,119}$`)

func chatAdapter(name, model string) (adapter, error) {
	a, ok := runtimeFor(name, false)
	if !ok {
		return adapter{}, errors.New("choose Codex CLI or Claude Code")
	}
	var options []string
	pos := len(a.args)
	if name == "codex" {
		pos-- // Keep the stdin marker last.
		options = append(options, "--no-read-memories")
	}
	if model != "" {
		if !chatModel.MatchString(model) {
			return adapter{}, errors.New("enter a model ID or leave it blank for CLI default")
		}
		options = append(options, "--model", model)
	}
	a.args = slices.Insert(a.args, pos, options...)
	return a, nil
}

func claudeText(data []byte) (string, error) {
	var result struct {
		Type, Subtype, Result string
		Failed                bool `json:"is_error"`
	}
	if json.Unmarshal(data, &result) != nil || result.Type != "result" || result.Subtype != "success" || result.Failed {
		return "", invalidReply
	}
	return result.Result, nil
}

func inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

// Discovery is passive. Reject checkout-local and relative PATH entries;
// resolve symlinks before showing the user what would actually run.
func executable(root, name string) (string, os.FileInfo) {
	if _, ok := runtimeFor(name, false); !ok {
		return "", nil
	}
	path, err := exec.LookPath(name)
	if err != nil || !filepath.IsAbs(path) || inside(root, path) {
		return "", nil
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil || inside(root, path) {
		return "", nil
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", nil
	}
	return path, info
}

// Never log prompts, raw stdout, stderr, or client diagnostics (which can
// contain private data). Bound the capture even for a broken CLI.
type capture struct{ buf bytes.Buffer }

func (b *capture) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > 128<<10 {
		return 0, invalidReply
	}
	return b.buf.Write(p)
}

func (a adapter) run(ctx context.Context, path, dir, prompt string) (string, error) {
	if dir == "" {
		temp, err := os.MkdirTemp("", "ghostplex-run-*")
		if err != nil {
			return "", errors.New("Cannot create a private working directory.")
		}
		defer os.RemoveAll(temp)
		dir = temp
	}
	cmd := exec.CommandContext(ctx, path, a.args...)
	cmd.Dir = dir
	cmd.WaitDelay = 2 * time.Second
	cancelGroup(cmd)
	var output capture
	cmd.Stdin, cmd.Stdout = strings.NewReader(prompt), &output
	if err := cmd.Run(); err != nil {
		return "", errors.New("CLI failed. Check its version and sign-in in Terminal. No draft saved.")
	}
	if !utf8.Valid(output.buf.Bytes()) {
		return "", invalidReply
	}
	return a.unwrap(output.buf.Bytes())
}
