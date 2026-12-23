package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newProject(t *testing.T) Project {
	t.Helper()
	t.Setenv("GHOSTPLEX_HOME", filepath.Join(t.TempDir(), "state"))
	t.Chdir(t.TempDir())
	if _, err := Locate(false); err == nil {
		t.Fatal("found uninitialized project")
	}
	p, err := Locate(true)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func put(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func contents(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestLocate(t *testing.T) {
	p := newProject(t)
	sub := filepath.Join(p.Root, "sub")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	if got, err := Locate(false); err != nil || got != p {
		t.Fatal(got, err)
	}
	nested, err := Locate(true)
	if err != nil || nested.Space == p.Space {
		t.Fatal(nested, err)
	}
	if got, err := Locate(false); err != nil || got != nested {
		t.Fatal(got, err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(sub, alias); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GHOSTPLEX_HOME", filepath.Join(alias, "local"))
	if _, err := Locate(true); err == nil {
		t.Fatal("initialized inside checkout")
	}
}

func TestMergeAndRepeat(t *testing.T) {
	p := newProject(t)
	const toml = "# preserve this comment\n[mcp_servers.other]\ncommand = 'unrelated'"
	put(t, ".codex/config.toml", toml)
	put(t, ".mcp.json", `{"mcpServers":{"other":{"command":"existing"}},"number":99999999999999999999}`)
	put(t, ".claude/settings.local.json", `{"permissions":{"allow":["Read"]},"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":"something else"}]}]}}`)
	for _, c := range clients {
		preview, err := p.Connect(c.name, Reader, true)
		if err != nil || !strings.Contains(preview, "-read-only") || strings.Contains(preview, "other") {
			t.Fatal(preview, err)
		}
		if _, err := p.Connect(c.name, Reader, false); err != nil {
			t.Fatal(err)
		}
		first := contents(t, c.mcp)
		if _, err := p.Connect(c.name, Reader, false); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Connect(c.name, Writer, false); err == nil {
			t.Fatal("silently upgraded permissions")
		}
		if contents(t, c.mcp) != first {
			t.Fatal("reconnect changed config")
		}
	}
	if got := contents(t, ".codex/config.toml"); !strings.HasPrefix(got, toml) {
		t.Fatal(got)
	}
	if got := contents(t, ".mcp.json"); !strings.Contains(got, "existing") || !strings.Contains(got, "99999999999999999999") {
		t.Fatal(got)
	}
	for range 2 {
		if _, err := p.Follow("export", false); err != nil {
			t.Fatal(err)
		}
	}
	got := contents(t, ".claude/settings.local.json")
	if !strings.Contains(got, "Read") || !strings.Contains(got, "something else") || strings.Count(got, "-follow") != 1 || strings.Contains(got, "Stop") {
		t.Fatal(got)
	}
}

func TestRefuseConflicts(t *testing.T) {
	p := newProject(t)
	for _, tt := range []struct{ name, path, data string }{
		{"codex", ".codex/config.toml", `[mcp_servers."ghostplex"]`},
		{"codex", ".codex/config.toml", `broken = `},
		{"claude", ".mcp.json", `{"mcpServers":{"ghostplex":{"command":"other"}}}`},
		{"claude", ".mcp.json", `{"mcpServers":{"ghostplex":{}},"mcpServers":{}}`},
		{"claude", ".mcp.json", `null`},
		{"cursor", ".cursor/mcp.json", `{"mcpServers":[]}`},
		{"cursor", ".cursor/mcp.json", `{} {}`},
	} {
		put(t, tt.path, tt.data)
		if _, err := p.Connect(tt.name, Writer, false); err == nil || contents(t, tt.path) != tt.data {
			t.Fatalf("failed to protect %s: %s", tt.path, tt.data)
		}
	}
}

func TestRefuseSymlinks(t *testing.T) {
	p := newProject(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "config.toml")
	put(t, file, "# global")
	if err := os.Symlink(dir, ".codex"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, ".mcp.json"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"codex", "claude"} {
		if _, err := p.Connect(name, Writer, false); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatal(err)
		}
	}
	if contents(t, file) != "# global" {
		t.Fatal("changed global file")
	}
}

func TestFollowPreflight(t *testing.T) {
	p := newProject(t)
	if _, err := p.Connect("cursor", Writer, false); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Follow("export", false); err == nil {
		t.Fatal("follow without a supported client")
	}
	for _, name := range []string{"claude", "codex"} {
		if _, err := p.Connect(name, Writer, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.Follow("invalid thread", false); err == nil {
		t.Fatal("invalid label")
	}
	put(t, ".codex/hooks.json", `{"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":"ghostplex hook -space /other -agent codex -thread old"}]}]}}`)
	if _, err := p.Follow("export", false); err == nil {
		t.Fatal("duplicated manual hook")
	}
	if _, err := os.Stat(".claude/settings.local.json"); !os.IsNotExist(err) {
		t.Fatal("partial install")
	}
	if b, err := ReadBinding(p.Space); err != nil || b.Thread != "" {
		t.Fatal(b, err)
	}
}

func TestReviewOnlyAndProbePreflight(t *testing.T) {
	p := newProject(t)
	for _, c := range clients {
		if _, err := p.Connect(c.name, ReviewOnly, false); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Connect(c.name, Writer, false); err == nil {
			t.Fatal("silently upgraded permissions")
		}
		if _, err := p.Probe(c.name); err == nil {
			t.Fatal("armed probe without hook")
		}
	}
	if _, err := p.Follow("main", false); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Probe("cursor"); err == nil {
		t.Fatal("armed MCP-only client")
	}
	if status, err := p.Status(); err != nil || strings.Count(status, "MCP review-only") != len(clients) || strings.Count(status, "following main") != 2 {
		t.Fatal(status, err)
	}
}

func TestDoctorNoManagedServers(t *testing.T) {
	p := newProject(t)
	report, err := p.Doctor(t.Context())
	if err == nil || !strings.Contains(report, "no project servers configured") || !strings.Contains(report, "Follow: off") {
		t.Fatal(report, err)
	}
	put(t, ".mcp.json", `{"private-key":1,"private-key":2}`)
	put(t, filepath.Join(p.Space, bindingFile), "invalid")
	report, err = p.Doctor(t.Context())
	if err == nil || !strings.Contains(report, "cannot parse") || !strings.Contains(report, "Follow: unknown") || strings.Contains(report, "private-key") {
		t.Fatal(report, err)
	}
	if _, err := os.Stat(filepath.Join(p.Space, "follow.sqlite")); !os.IsNotExist(err) {
		t.Fatal("doctor created follow state")
	}
}

func TestPickupNeedsManagedConnection(t *testing.T) {
	p := newProject(t)
	if err := p.SetPickup("claude", true); err == nil {
		t.Fatal("enabled without Follow")
	}
	if err := p.SetPickup("claude", false); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Connect("claude", Reader, false); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Follow("main", false); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"codex", "cursor", "gemini", "other"} {
		if err := p.SetPickup(name, true); err == nil {
			t.Fatal("enabled without managed hook", name)
		}
	}
	for range 2 {
		if err := p.SetPickup("claude", true); err != nil {
			t.Fatal(err)
		}
	}
	b, err := ReadBinding(p.Space)
	if err != nil || len(b.Pickup) != 1 {
		t.Fatal(b, err)
	}
	if auto, pickup := b.HookPermissions(p.Space, "claude"); auto || !pickup {
		t.Fatal(auto, pickup)
	}
	if err := os.Remove(".mcp.json"); err != nil {
		t.Fatal(err)
	}
	if auto, pickup := b.HookPermissions(p.Space, "claude"); auto || pickup {
		t.Fatal("pickup active without connection")
	}
	if err := p.SetPickup("claude", false); err != nil {
		t.Fatal(err)
	}
	if err := p.SetPickup("claude", true); err == nil {
		t.Fatal("enabled without connection")
	}
	if _, err := p.Connect("claude", Reader, false); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(".claude/settings.local.json"); err != nil {
		t.Fatal(err)
	}
	if err := p.SetPickup("claude", true); err == nil {
		t.Fatal("enabled without managed hook")
	}
	if b, err := ReadBinding(p.Space); err != nil || len(b.Pickup) != 0 || b.PickupRoot != "" || b.Thread != "main" {
		t.Fatal(b, err)
	}
}
