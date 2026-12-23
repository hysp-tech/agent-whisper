package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMuseGlobalProfile(t *testing.T) {
	p := newProject(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	path := filepath.Join(dir, "muse", "settings.json")
	put(t, filepath.Join(dir, "muse"), "#!/bin/sh\nexit 1")
	if err := os.Chmod(filepath.Join(dir, "muse"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	s, err := p.Discover()
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, choice := range s.Choices {
		if choice.Name == "muse" {
			found = choice.Detected && choice.Global() && !choice.Selected && !choice.HasHooks && choice.Access == Reader
		}
	}
	if !found {
		t.Fatal(s.Choices)
	}
	if err := os.Remove(filepath.Join(dir, "muse")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Connect("muse", Writer, false); err == nil {
		t.Fatal("global write")
	}
	if _, err := p.ConnectionPlan("muse", Writer); err == nil {
		t.Fatal("global write")
	}
	put(t, path, `{"schema_version":1,"theme":"private-setting","mcp_servers":{"other":{"command":"keep"}}}`)
	if p.DashboardGlobal("muse") != "" {
		t.Fatal("inspected without opt-in")
	}
	plan, err := p.ConnectionPlan("muse", ReviewOnly)
	if err != nil || !plan.ExpandsGlobal || !strings.Contains(plan.Preview, path) || strings.Contains(plan.Preview, "private-setting") {
		t.Fatal(plan, err)
	}
	if strings.Contains(contents(t, path), "ghostplex") {
		t.Fatal("preview wrote settings")
	}
	for _, e := range plan.edits {
		if err := e.apply(); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := load(path, "mcp_servers")
	if err != nil {
		t.Fatal(err)
	}
	spec := cfg.section["ghostplex"].(object)
	if spec["transport"] != "stdio" || spec["enabled"] != true || spec["mode"] != "optional" || cfg.root["theme"] != "private-setting" || cfg.section["other"].(object)["command"] != "keep" || cfg.root["mcpServers"] != nil {
		t.Fatal(cfg.root)
	}
	if p.DashboardGlobal("muse") != ReviewOnly || p.MuseApp() {
		t.Fatal("wrong access")
	}
	for _, mode := range []Access{Reader, ReviewOnly} {
		plan, err := p.ConnectionPlan("muse", mode)
		if err != nil || plan.ExpandsGlobal != (mode == ReviewOnly) {
			t.Fatal(plan, err)
		}
		for _, e := range plan.edits {
			if err := e.apply(); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, invalid := range []string{`{}`, `{"schema_version":2}`, `{"schema_version":1,"schema_version":1}`, `{"schema_version":1,"mcp_servers":{"ghostplex":{"command":"other"}}}`} {
		put(t, path, invalid)
		if _, err := p.ConnectionPlan("muse", Reader); err == nil || contents(t, path) != invalid || p.DashboardGlobal("muse") != other {
			t.Fatal(invalid, err)
		}
	}
	t.Setenv("XDG_CONFIG_HOME", "relative")
	if _, err := p.ConnectionPlan("muse", Reader); err == nil {
		t.Fatal("relative global path")
	}
}
