package project

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorPreviewGuards(t *testing.T) {
	p := newProject(t)
	old := p
	old.Binary = filepath.Join(t.TempDir(), "whisper")
	for _, c := range clients {
		if _, err := old.Connect(c.name, Writer, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := old.Follow("work", false); err != nil {
		t.Fatal(err)
	}
	before := map[string]string{}
	for _, c := range clients {
		before[c.mcp] = strings.NewReplacer(`"ghostplex":`, `"whisper":`, `[mcp_servers.ghostplex]`, `[mcp_servers.whisper]`).Replace(contents(t, c.mcp))
		put(t, c.mcp, before[c.mcp])
		if c.hooks != "" {
			before[c.hooks] = contents(t, c.hooks)
		}
	}
	binding := filepath.Join(p.Space, bindingFile)
	before[binding] = contents(t, binding)
	for _, path := range []string{".gemini/settings.json", ".codex/hooks.json", binding} {
		plan, err := p.ConnectionDoctor(t.Context())
		if err != nil || len(plan.targets) != 4 {
			t.Fatal(plan, err)
		}
		put(t, path, before[path]+" ")
		if _, err := plan.Apply(t.Context()); err == nil || !strings.Contains(err.Error(), "changed") {
			t.Fatal("accepted stale preview", err)
		}
		if contents(t, path) != before[path]+" " {
			t.Fatal("overwrote edit", path)
		}
		put(t, path, before[path])
		for name, want := range before {
			if contents(t, name) != want {
				t.Fatal("partial repair", name)
			}
		}
	}
	// Never reactivate a suspended automatic publisher or queue pickup.
	b, _ := json.Marshal(Binding{Agents: []string{"claude", "codex"}, Thread: "work", Automatic: []string{"claude"}, AutoRoot: p.Root, Pickup: []string{"codex"}, PickupRoot: p.Root})
	put(t, binding, string(b))
	put(t, ".cursor/mcp.json", strings.Replace(before[".cursor/mcp.json"], `"command":`, `"custom":"do not display","command":`, 1))
	put(t, ".gemini/settings.json", strings.Replace(before[".gemini/settings.json"], `"-space",`, `"-space", "another-space",`, 1))
	plan, err := p.ConnectionDoctor(t.Context())
	if err != nil || plan.HasRepairs() || strings.Contains(plan.Preview, "do not display") {
		t.Fatal(plan, err)
	}
	for _, check := range plan.Checks {
		if check.Status != "Review" {
			t.Fatal(check)
		}
	}
	if _, err := plan.Apply(t.Context()); err == nil {
		t.Fatal("applied empty plan")
	}
	put(t, binding, before[binding])
	put(t, ".claude/settings.local.json", `{"hooks":{"UserPromptSubmit":[{"hooks":[{"command":"custom hook -space elsewhere"}]}]}}`)
	put(t, ".gemini/settings.json", "not JSON")
	plan, err = p.ConnectionDoctor(t.Context())
	if err != nil || len(plan.targets) != 1 || plan.targets[0].name != "codex" {
		t.Fatal(plan, err)
	}
}

func TestRepairRollback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "existing")
	put(t, path, "old")
	e, err := read(path)
	if err != nil {
		t.Fatal(err)
	}
	e.after = []byte("new")
	created := edit{path: filepath.Join(dir, "new"), mode: 0600, after: []byte("created")}
	// Simulate a later write invalidating its snapshot after preflight.
	if err := applyWithRollback([]edit{e, created, e}); err == nil {
		t.Fatal("expected stale write")
	}
	if contents(t, path) != "old" {
		t.Fatal("did not restore original")
	}
	if _, err := os.Stat(created.path); !os.IsNotExist(err) {
		t.Fatal("did not undo creation", err)
	}
}
