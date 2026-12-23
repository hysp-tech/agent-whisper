package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpgradeHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GHOSTPLEX_HOME", "")
	t.Setenv("AGENT_WHISPER_HOME", "")
	t.Chdir(t.TempDir())
	if got, err := storageHome(); err != nil || got != filepath.Join(home, ".ghostplex") {
		t.Fatal(got, err)
	}
	legacy := filepath.Join(home, ".agent-whisper")
	t.Setenv("AGENT_WHISPER_HOME", legacy)
	p, err := Locate(true)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENT_WHISPER_HOME", "")
	if got, err := Locate(false); err != nil || got != p {
		t.Fatal(got, err)
	}
	if err := os.Mkdir(filepath.Join(home, ".ghostplex"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Locate(true); err == nil {
		t.Fatal("ambiguous homes")
	}
	t.Setenv("GHOSTPLEX_HOME", legacy)
	if got, err := Locate(false); err != nil || got != p {
		t.Fatal(got, err)
	}
}

func TestMigrateManagedConnections(t *testing.T) {
	p := newProject(t)
	old := p
	old.Binary = filepath.Join(t.TempDir(), "whisper")
	put(t, ".codex/config.toml", "# keep me\n")
	put(t, ".claude/settings.local.json", `{"permissions":{"allow":["mcp__whisper__whisper_resume"]}}`)
	for i, c := range clients {
		mode := []Access{Writer, ReviewOnly, Reader, ReviewOnly}[i]
		if _, err := old.Connect(c.name, mode, false); err != nil {
			t.Fatal(err)
		}
		before := strings.Replace(contents(t, c.mcp), `"ghostplex":`, `"whisper":`, 1)
		if c.name == "codex" {
			before = strings.Replace(before, "[mcp_servers.ghostplex]", "[mcp_servers.whisper]", 1)
		}
		put(t, c.mcp, before)
		if c.hooks != "" {
			e, err := old.managedHooks(c, c.name == "claude")
			if err != nil {
				t.Fatal(err)
			}
			if err := e.apply(); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := p.Connect(c.name, mode, false); err == nil {
			t.Fatal("duplicate connection")
		}
		if report, err := p.Migrate(c.name, false); err != nil || !strings.Contains(report, string(mode)) || contents(t, c.mcp) != before {
			t.Fatal(report, err)
		}
		for range 2 {
			if _, err := p.Migrate(c.name, true); err != nil {
				t.Fatal(err)
			}
		}
		if _, got, err := p.server(c); err != nil || got != mode {
			t.Fatal(got, err)
		}
		if c.hooks != "" {
			e, err := p.managedHooks(c, c.name == "claude")
			if err != nil || e.after != nil || strings.Contains(string(e.before), old.Binary) {
				t.Fatal("wrong hooks", err)
			}
		}
	}
	if !strings.Contains(contents(t, ".codex/config.toml"), "# keep me") || !strings.Contains(contents(t, ".claude/settings.local.json"), "mcp__whisper__whisper_resume") {
		t.Fatal("lost unrelated settings")
	}
}

func TestMigrateRejectsConflict(t *testing.T) {
	p := newProject(t)
	old := p
	old.Binary = filepath.Join(t.TempDir(), "whisper")
	if _, err := old.Connect("claude", Reader, false); err != nil {
		t.Fatal(err)
	}
	before := strings.Replace(contents(t, ".mcp.json"), `"ghostplex":`, `"whisper":`, 1)
	put(t, ".mcp.json", before)
	put(t, ".claude/settings.local.json", `{"hooks":{"Stop":[{"hooks":[{"command":"custom hook -space elsewhere"}]}]}}`)
	if _, err := p.Migrate("claude", true); err == nil || contents(t, ".mcp.json") != before {
		t.Fatal("partial upgrade")
	}
	put(t, ".claude/settings.local.json", `{}`)
	for _, data := range []string{strings.Replace(before, p.Space, "other", 1), strings.Replace(before, `"whisper":`, `"ghostplex":{},"whisper":`, 1)} {
		put(t, ".mcp.json", data)
		if _, err := p.Migrate("claude", true); err == nil || contents(t, ".mcp.json") != data {
			t.Fatal("overwrote conflict")
		}
	}
}

func TestMigrateGlobalRequiresReceipt(t *testing.T) {
	p := newProject(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	old := p
	old.Binary = filepath.Join(t.TempDir(), "whisper")
	c, err := setupClient("muse")
	if err != nil {
		t.Fatal(err)
	}
	edits, _, err := old.planGlobal(c, ReviewOnly)
	if err != nil {
		t.Fatal(err)
	}
	before := strings.Replace(string(edits[0].after), `"ghostplex":`, `"whisper":`, 1)
	put(t, c.mcp, before)
	if _, err := p.Migrate("muse", true); err == nil || contents(t, c.mcp) != before {
		t.Fatal("no receipt")
	}
	if _, err := p.ConnectionPlan("muse", LegacyGlobal); err == nil || p.DashboardGlobal("muse") != "" {
		t.Fatal("desktop upgrade without receipt")
	}
	if err := edits[1].apply(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(before, p.Space, "another-space", 1),
		strings.Replace(before, `"whisper":`, `"ghostplex":{},"whisper":`, 1),
		strings.Replace(before, `"command":`, `"extra":true,"command":`, 1),
	} {
		put(t, c.mcp, bad)
		if _, err := p.ConnectionPlan("muse", LegacyGlobal); err == nil || p.DashboardGlobal("muse") != other || contents(t, c.mcp) != bad {
			t.Fatal("offered upgrade for mismatched profile")
		}
	}
	put(t, c.mcp, before)
	plan, err := p.ConnectionPlan("muse", LegacyGlobal)
	if err != nil || plan.ExpandsGlobal || p.DashboardGlobal("muse") != LegacyGlobal {
		t.Fatal(plan, err)
	}
	put(t, p.globalReceipt("muse"), "revoked")
	if _, err := plan.Apply(t.Context()); err == nil || contents(t, c.mcp) != before {
		t.Fatal("upgraded after receipt changed")
	}
	put(t, p.globalReceipt("muse"), c.mcp)
	if _, err := p.Migrate("muse", true); err != nil || p.DashboardGlobal("muse") != ReviewOnly {
		t.Fatal(err)
	}
}
