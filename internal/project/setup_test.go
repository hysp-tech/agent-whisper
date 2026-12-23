package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupPreflight(t *testing.T) {
	t.Setenv("AGENT_WHISPER_HOME", filepath.Join(t.TempDir(), "space"))
	t.Chdir(t.TempDir())
	p, err := SetupTarget()
	if err != nil {
		t.Fatal(err)
	}
	s, err := p.Discover()
	if err != nil {
		t.Fatal(err)
	}
	for i := range s.Choices {
		c := &s.Choices[i]
		if c.Name == "desktop" && c.Selected {
			t.Fatal("desktop default")
		}
		c.Selected = c.Name == "claude" || c.Name == "codex"
	}
	s.Choices[0].Auto = true
	if _, err := s.Plan(); err == nil {
		t.Fatal("automatic writing allowed with review-only")
	}
	s.Choices[0].Auto = false
	plan, err := s.Plan()
	if err != nil {
		t.Fatal(err)
	}
	put(t, ".codex/hooks.json", `{"hooks":{"UserPromptSubmit":{}}}`)
	if _, err := plan.Apply(t.Context()); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatal(err)
	}
	if _, err := s.Plan(); err == nil {
		t.Fatal("bad hook accepted")
	}
	for _, path := range []string{p.Space, ".mcp.json", ".codex/config.toml", ".claude"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("partial change", path)
		}
	}
}

func TestSetupRemovedWriter(t *testing.T) {
	p := newProject(t)
	if _, err := p.Connect("claude", Writer, false); err != nil {
		t.Fatal(err)
	}
	s, err := p.Discover()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(".mcp.json"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Plan(); err == nil || !strings.Contains(err.Error(), "removed") {
		t.Fatal("restored removed writer", err)
	}
}

func TestInvalidFollowBinding(t *testing.T) {
	for _, data := range []string{``, `{"thread":"main"}`, `{"thread":"main","agents":["codex","codex"]}`, `{"thread":"main","agents":["claude"],"automatic":["codex"],"auto_root":"/project"}`, `{"thread":"main","agents":["codex"],"automatic":["codex"]}`} {
		if _, err := decodeBinding([]byte(data)); err == nil {
			t.Fatalf("accepted %q", data)
		}
	}
}

func TestSetupExistingThread(t *testing.T) {
	p := newProject(t)
	if _, err := p.Connect("claude", Reader, false); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Follow("work", false); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("src", 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir("src")
	got, err := SetupTarget()
	if err != nil || got != p {
		t.Fatal(got, err)
	}
	s, err := got.Discover()
	if err != nil {
		t.Fatal(err)
	}
	if s.Thread() != "work" || s.Choices[0].Access != Reader || !s.Choices[0].Receive {
		t.Fatal(s.Choices)
	}
	for i := range s.Choices {
		s.Choices[i].Selected = i == 0
	}
	plan, err := s.Plan()
	if err != nil {
		t.Fatal(err)
	}
	if plan.binding.after != nil || plan.removeBinding || !strings.Contains(plan.Preview, "receive work") {
		t.Fatal(plan.Preview)
	}
	if err := p.Unfollow(); err != nil {
		t.Fatal(err)
	}
	if _, err := plan.Apply(t.Context()); err == nil {
		t.Fatal("ignored change to Follow")
	}
}
