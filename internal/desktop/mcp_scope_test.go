package desktop

import (
	"errors"
	"path/filepath"
	"testing"
)

// Seed discovery results without contacting an endpoint. Use real registries
// and the normal bridge for all configuration and permission changes.
func testedServer(t *testing.T, s *session, shared bool, group, ticket string, names ...string) string {
	t.Helper()
	ctx := t.Context()
	view, err := s.handle(ctx, request{Action: "environments", Global: shared})
	if err != nil {
		t.Fatal(err)
	}
	edit := environmentEdit{Environment: group, Config: serverConfig{Name: ticket, Transport: "https", Target: "https://example.invalid/mcp", Keys: []string{"Bearer"}}, Values: map[string]string{"Bearer": "private-" + ticket}}
	if _, err = s.handle(ctx, request{Action: "saveServer", Global: shared, Base: view.(environmentView).Version, EnvironmentEdit: edit}); err != nil {
		t.Fatal(err)
	}
	db, v, err := openRegistry(ctx, s.registrySpace(shared))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	inputs := map[string]map[string]string{}
	for _, n := range names {
		inputs[n] = map[string]string{}
	}
	for _, env := range v.Environments {
		if env.ID != group {
			continue
		}
		server := &env.Servers[len(env.Servers)-1]
		server.Last = &discoveryResult{Ticket: ticket, Tools: names, Inputs: inputs}
		if err := v.commit(ctx, db); err != nil {
			t.Fatal(err)
		}
		return server.ID
	}
	t.Fatal("group not found")
	return ""
}

func TestMCPScopeAndOverrides(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	a, b := registrySession(t), registrySession(t)
	a.project.Space = filepath.Join(root, "projects", "alpha")
	b.project.Space = filepath.Join(root, "projects", "beta")
	b.envVault = a.envVault
	id := testedServer(t, a, true, "default", "shared", "lookup", "search")
	testedServer(t, a, false, "default", "local", "lookup", "read")
	group := editRegistry(t, a, "saveEnvironment", 2, environmentEdit{Name: "Other"}).Environments[1].ID
	testedServer(t, a, false, group, "second", "write")
	const key = "g//shared:lookup"
	tools, err := a.resolveTools(ctx, key+"\nlocal:read\nsecond:write")
	if err != nil || len(tools) != 3 {
		t.Fatal(tools, err)
	}
	for _, tool := range tools {
		values, err := a.serverValues(tool.server, tool.ref)
		if err != nil || values["Bearer"] != "private-"+tool.server.Name {
			t.Fatal(tool.Name, err)
		}
	}
	for _, selection := range []string{"shared:lookup", "g//local:read", key + "\nlocal:lookup"} {
		if _, err := a.resolveTools(ctx, selection); err == nil {
			t.Fatal("invalid selection", selection)
		}
	}
	if _, err := b.resolveTools(ctx, "local:read"); !errors.Is(err, errSelection) {
		t.Fatal("project leaked", err)
	}
	r := request{Action: "projectServer", Base: 5, EnvironmentEdit: environmentEdit{Server: id}}
	for _, enabled := range []bool{false, true} {
		r.Enabled = enabled
		view, err := a.handle(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		r.Base++
		if _, err := a.resolveTools(ctx, key); !errors.Is(err, errSelection) {
			t.Fatal("old grant restored", enabled, err)
		}
		other, err := b.resolveTools(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		if v, err := b.serverValues(other[0].server, other[0].ref); err != nil || v["Bearer"] != "private-shared" {
			t.Fatal("shared credential", err)
		}
		fresh := other[0].server.selectionTicket(view.(environmentView).Overrides)
		if !enabled {
			if fresh != "" {
				t.Fatal("blocked server still selectable")
			}
			if _, err := a.handle(ctx, request{Action: "startDiscovery", Global: true, Base: 2, EnvironmentEdit: environmentEdit{Environment: "default", Server: id}}); !errors.Is(err, errSelection) {
				t.Fatal("blocked discovery", err)
			}
		} else {
			if _, err := a.resolveTools(ctx, fresh+":lookup"); err != nil {
				t.Fatal(err)
			}
			if _, err := b.resolveTools(ctx, fresh+":lookup"); err == nil {
				t.Fatal("epoch leaked")
			}
		}
	}
}

func TestMCPManagerDefaultsAndUsage(t *testing.T) {
	s := registrySession(t)
	ctx := t.Context()
	testedServer(t, s, true, "default", "docs", "lookup", "read")
	web := toolPolicy{Mode: "research", Web: true}
	if err := s.saveTools(ctx, request{Client: "codex", Thread: "existing", Tools: web, SetDefault: true}); err != nil {
		t.Fatal(err)
	}
	both := toolPolicy{Mode: "custom", Web: true, MCP: "g//docs:lookup\ng//docs:read"}
	r := request{Action: "setMCPDefaults", Tools: toolPolicy{MCP: both.MCP}}
	if _, err := s.handle(ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err := s.handle(ctx, r); !errors.Is(err, toolsChanged) {
		t.Fatal("stale defaults", err)
	}
	if err := s.saveTools(ctx, request{Client: "codex", Thread: "pinned", Tools: both, PreviousTools: both}); err != nil {
		t.Fatal(err)
	}
	usage, err := s.mcpUsage(ctx)
	if err != nil || usage.Default != both.MCP || usage.Counts["g//docs"] != 1 {
		t.Fatal(usage, err)
	}
	if _, err := s.handle(ctx, request{Action: "setMCPDefaults", PreviousTools: both}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]toolPolicy{"existing": web, "pinned": both, "fresh": web} {
		c, err := s.conversation(ctx, name, 0)
		if err != nil || c.Tools != want {
			t.Fatal(name, c, err)
		}
	}
	// Web is off in this thread, but the MCP shortcut must not change the
	// independent project Web preference when saving its selections.
	mcpOnly := toolPolicy{Mode: "custom", MCP: both.MCP}
	if err := s.saveTools(ctx, request{Client: "claude", Thread: "fresh", PreviousTools: web, Tools: mcpOnly, SetDefault: true, MCPOnly: true, DefaultTools: web}); err != nil {
		t.Fatal(err)
	}
	if c, err := s.conversation(ctx, "fresh", 0); err != nil || c.Tools != mcpOnly || c.DefaultTools != both {
		t.Fatal(c, err)
	}
}

func TestImportMCPServerMap(t *testing.T) {
	text := `{"mcpServers":{"Local":{"command":"/opt/local","args":["--stdio"]},"Docs":{"url":"https://example.invalid/mcp","type":"http"}}}`
	doc, err := parseEnvironment(&text)
	if err != nil || len(doc.Servers) != 2 || doc.Servers[0].Transport != "https" || doc.Servers[1].Transport != "stdio" {
		t.Fatal(doc, err)
	}
	for _, entry := range []string{`"command":"relative"`, `"command":"/bin/local","env":{}`, `"url":"https://example.invalid","headers":{}`, `"url":"https://example.invalid","command":"/bin/local"`, `"url":"http://example.invalid"`} {
		raw := `{"mcpServers":{"Example":{` + entry + `}}}`
		if _, err := parseEnvironment(&raw); err == nil {
			t.Fatal(entry)
		}
	}
}
