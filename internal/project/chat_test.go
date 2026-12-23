package project

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestChatModes(t *testing.T) {
	p := newProject(t)
	c := client{name: "desktop", mcp: filepath.Join(t.TempDir(), "claude_desktop_config.json")}
	if _, _, err := p.planGlobal(c, Writer); err == nil {
		t.Fatal("Chat writer allowed")
	}
	put(t, c.mcp, `{"mcpServers":{"other":{"command":"keep"}},"preferences":{"number":1234567890123456789}}`)
	previous := absent
	for _, want := range []Access{Reader, ReviewOnly, ReviewOnly, Reader} {
		edits, before, err := p.planGlobal(c, want)
		if err != nil || before != previous {
			t.Fatal(before, err)
		}
		if (edits[0].after == nil) != (want == previous) {
			t.Fatal("unexpected rewrite")
		}
		for _, e := range edits {
			if err := e.apply(); err != nil {
				t.Fatal(err)
			}
		}
		cfg, got, err := p.globalServer(c)
		if err != nil || got != want || cfg.section["other"].(object)["command"] != "keep" || cfg.root["preferences"].(object)["number"] != json.Number("1234567890123456789") {
			t.Fatal(got, err)
		}
		previous = want
	}
	for _, spec := range []object{p.spec(c, Writer), (Project{Space: "/different", Binary: p.Binary}).spec(c, ReviewOnly), (Project{Space: p.Space, Binary: "/different"}).spec(c, Reader)} {
		data, err := json.Marshal(object{"mcpServers": object{"ghostplex": spec}})
		if err != nil {
			t.Fatal(err)
		}
		put(t, c.mcp, string(data))
		if _, _, err := p.planGlobal(c, ReviewOnly); err == nil || contents(t, c.mcp) != string(data) {
			t.Fatal("accepted unrelated Chat entry")
		}
	}
}
