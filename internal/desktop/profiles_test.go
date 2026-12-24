//go:build darwin || linux

package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPrivateProfiles(t *testing.T) {
	s := chatFixture(t, `exit 1`)
	ctx := t.Context()
	old := chatRequest(t, s, "codex", "unsent")
	profiles := map[string]harnessProfile{
		"codex":  {Model: "private-model", Effort: "high", Verbosity: "medium", History: 2, Timeout: 15},
		"claude": {Model: "sonnet", Budget: 2},
		"cursor": {Model: "auto"},
	}
	if _, err := s.handle(ctx, request{Action: "saveProfiles", Profiles: profiles}); err != nil {
		t.Fatal(err)
	}
	other := &session{project: s.project}
	// A competing edit to one tab invalidates the entire save.
	if err := other.saveProfiles(ctx, map[string]harnessProfile{
		"codex": {Version: 1, Model: "another"}, "claude": {Budget: 20},
	}); !errors.Is(err, profileChanged) {
		t.Fatal("stale profile not rejected", err)
	}
	c, err := other.conversation(ctx, "another-thread", 0)
	if err != nil || len(c.Turns) != 0 || len(c.Harnesses) != 3 {
		t.Fatal(c, err)
	}
	for name, want := range profiles {
		want.Version = 1
		if c.Profiles[name] != want {
			t.Fatal(name, c.Profiles[name])
		}
	}
	for _, old.Action = range []string{"chatPreview", "chatSend"} {
		if _, err := s.handle(ctx, old); !errors.Is(err, profileChanged) {
			t.Fatal("stale request not rejected", err)
		}
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("TRACE"), "args")); !os.IsNotExist(err) {
		t.Fatal("profile edit invoked a CLI")
	}
	if strings.Contains(s.respond(`{"Action":"snapshot","Thread":"main"}`), "private-model") {
		t.Fatal("private settings in shared snapshot")
	}
	if err := s.saveProfiles(ctx, map[string]harnessProfile{"codex": {Version: 1}}); err != nil {
		t.Fatal(err)
	}
	c, err = other.conversation(ctx, "main", 0)
	if err != nil || c.Profiles["codex"] != (harnessProfile{Version: 2}) || c.Profiles["claude"].Budget != 2 {
		t.Fatal("reset", c, err)
	}
}

func TestProfileArgumentsAndContext(t *testing.T) {
	s := chatFixture(t, `case "$0" in
 *codex) printf answer ;;
 *) printf '%s' '{"type":"result","subtype":"success","result":"answer"}' ;;
esac`)
	ctx := t.Context()
	if err := s.saveProfiles(ctx, map[string]harnessProfile{
		"codex":  {Model: "project-default", Effort: "high", Verbosity: "low", History: 2},
		"claude": {Model: "sonnet", Effort: "max", Budget: 3, History: -1},
		"cursor": {Model: "custom-id", Effort: "medium"},
	}); err != nil {
		t.Fatal(err)
	}
	for i, step := range []struct{ name, text, override, model, flags string }{
		{"codex", "first question", "once", "once", "--effort\nhigh\n--verbosity\nlow\n--model\nonce\n--no-read-memories\n-\n"},
		{"claude", "second question", "", "sonnet", "--effort\nmax\n--max-budget-usd\n3\n--model\nsonnet\n"},
		{"cursor", "third question", "", "custom-id", "--model\ncustom-id[effort=medium]\n"},
		{"codex", "last question", "", "project-default", "--model\nproject-default\n"},
	} {
		r := chatRequest(t, s, step.name, step.text)
		r.Action, r.Model, r.Pin = "chatPreview", step.override, "keep this pin"
		preview, err := s.chat(ctx, r)
		if err != nil || !strings.Contains(preview, r.Pin) || strings.Contains(preview, step.model) ||
			(i == 1 && !strings.Contains(preview, `"History": []`)) ||
			(i == 3 && (strings.Contains(preview, "first question") || !strings.Contains(preview, "second question") || !strings.Contains(preview, "third question"))) {
			t.Fatal(step.name, preview, err)
		}
		r.Action = "chatSend"
		if _, err := s.handle(ctx, r); err != nil {
			t.Fatal(err)
		}
		c := waitChat(t, s, "completed")
		args := trace(t, "args")
		if trace(t, "stdin") != preview || c.latest().Model != step.model || !strings.Contains(args, step.flags) || strings.Contains(args, "--force") {
			t.Fatal(step.name, c.latest(), args)
		}
		s.shutdown()
		s = &session{project: s.project}
		t.Cleanup(s.shutdown)
	}
}

func TestProfileValidation(t *testing.T) {
	s := chatFixture(t, "exit 1")
	for _, test := range []struct {
		name string
		p    harnessProfile
	}{
		{"unknown", harnessProfile{}}, {"codex", harnessProfile{Model: "--force"}},
		{"cursor", harnessProfile{Model: "model[fast=true]"}}, {"cursor", harnessProfile{Model: "Auto", Effort: "high"}},
		{"cursor", harnessProfile{Effort: "low"}}, {"codex", harnessProfile{Effort: "unbounded"}},
		{"claude", harnessProfile{Verbosity: "low"}}, {"codex", harnessProfile{Verbosity: "invalid"}},
		{"cursor", harnessProfile{Budget: 2}}, {"claude", harnessProfile{Budget: 101}},
		{"claude", harnessProfile{History: 1000}}, {"codex", harnessProfile{Timeout: -1}},
	} {
		if err := s.saveProfiles(t.Context(), map[string]harnessProfile{test.name: test.p}); err == nil {
			t.Fatal("accepted", test)
		}
	}
	if _, err := os.Stat(filepath.Join(s.project.Space, chatFile)); !os.IsNotExist(err) {
		t.Fatal("invalid settings created database")
	}
	if (harnessProfile{}).duration() != 5*time.Minute || (harnessProfile{Timeout: 15}).duration() != 15*time.Minute {
		t.Fatal("wrong profile timeout")
	}
}
