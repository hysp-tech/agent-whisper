package desktop

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEnvironmentTransfer(t *testing.T) {
	s := registrySession(t)
	ctx := t.Context()
	item := environmentEdit{Environment: "default", Config: serverConfig{Name: "Demo", Transport: "https", Target: "https://example.invalid/mcp", Keys: []string{"Bearer"}}, Values: map[string]string{"Bearer": "private-demo"}}
	v := editRegistry(t, s, "saveServer", 0, item)
	original := v.Environments[0].Servers[0]
	out, err := s.handle(ctx, request{Action: "exportEnvironment", Base: 1, EnvironmentEdit: item})
	if err != nil {
		t.Fatal(err)
	}
	text := out.(string)
	for _, hidden := range []string{"private-demo", original.ID, "Values", "Refs", "Enabled", "Last", "Ticket"} {
		if strings.Contains(text, hidden) {
			t.Fatal(text)
		}
	}
	req := request{Action: "previewEnvironment", Text: &text, Base: 1}
	preview, err := s.handle(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if editRegistry(t, s, "environments", 0, environmentEdit{}).Version != 1 || s.discovery != nil {
		t.Fatal("preview mutated or executed")
	}
	req.Action = "importEnvironment"
	if _, err := s.handle(ctx, req); err == nil {
		t.Fatal("overwrote environment")
	}
	doc := preview.(environmentDocument)
	doc.Name = "Copy"
	b, _ := json.Marshal(doc)
	text = string(b)
	imported, err := s.handle(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	env := imported.(environmentView).Environments[1]
	srv := env.Servers[0]
	if env.ID == "default" || srv.ID == original.ID || srv.Enabled || !srv.NeedsValues || srv.Last != nil || !srv.serverConfig.same(original.serverConfig) || len(s.envVault.(fakeVault)) != 1 {
		t.Fatal(env)
	}
	item.Environment = env.ID
	item.Server = srv.ID
	item.Values = nil
	for _, action := range []string{"startDiscovery", "enableServer", "saveServer"} {
		if _, err := s.handle(ctx, request{Action: action, Enabled: true, Base: 2, EnvironmentEdit: item}); err == nil {
			t.Fatal(action, "without values")
		}
	}
	item.Values = map[string]string{"Bearer": "different-demo"}
	v = editRegistry(t, s, "saveServer", 2, item)
	srv = v.Environments[1].Servers[0]
	if srv.Enabled || srv.NeedsValues || len(s.envVault.(fakeVault)) != 2 {
		t.Fatal(srv)
	}
}
func TestTemplateValidation(t *testing.T) {
	s := registrySession(t)
	s.project.Binary = "/bin/ghostplex"
	for _, template := range s.environmentTemplates() {
		b, _ := json.Marshal(template)
		text := string(b)
		if _, err := parseEnvironment(&text); err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{text + "{}", strings.Replace(text, "v1", "v2", 1), strings.Replace(text, `"Transport":`, `"Values":{"key":"never-echo"},"Transport":`, 1), strings.Replace(text, `"Transport":`, `"Enabled":true,"Transport":`, 1), strings.Repeat("x", templateLimit+1)} {
			if _, err := parseEnvironment(&bad); err == nil || strings.Contains(err.Error(), "never-echo") {
				t.Fatal("bad import", err)
			}
		}
	}
}
