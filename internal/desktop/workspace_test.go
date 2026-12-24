//go:build darwin || linux

package desktop

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hysp-tech/ghostplex/internal/localdb"
)

func TestWorkspaceLegacyAndRevisions(t *testing.T) {
	s := chatFixture(t, `printf '%s' '{"type":"result","subtype":"success","result":"<html>New</html>"}'`)
	ctx := t.Context()
	// A v0.21 database must still render before the first v0.22 write.
	db, err := localdb.Open(s.project.Space, chatFile, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(strings.TrimSuffix(chatSchema, workspaceSchema)); err != nil {
		t.Fatal(err)
	}
	seed := func(thread, answer string) int64 {
		t.Helper()
		var id int64
		err := db.QueryRow(`INSERT INTO turns(thread,harness,model,pin,question,answer,state,started) VALUES(?,'codex','','','Question',?,'completed','') RETURNING id`, thread, answer).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	id := seed("main", "```js\nother source\n```\n\n```html\n<html>Original</html>\n```")
	other := seed("another", "elsewhere")
	c, err := s.conversation(ctx, "main", 0)
	if err != nil || c.latest().ID != id || c.Panel != nil || c.latest().Revision != nil {
		t.Fatal(c, err)
	}
	if ok, err := hasWorkspace(ctx, db); err != nil || ok {
		t.Fatal("reading modified the database", err)
	}
	panel := &artifactPanel{artifactRef: artifactRef{Turn: id, Block: 1}, Width: 54, Open: true}
	if _, err := s.handle(ctx, request{Action: "chatPanel", Thread: "main", Panel: panel}); err != nil {
		t.Fatal(err)
	}
	for range chatPageSize {
		seed("main", "unrelated reply")
	}
	r := chatRequest(t, s, "claude", "Update the colors")
	r.Action = "chatPreview"
	r.Revision = &artifactRevision{artifactRef: panel.artifactRef, Language: "html", Source: "<html>Original</html>"}
	prompt, err := s.chat(ctx, r)
	if err != nil || strings.Contains(prompt, "other source") || strings.Contains(prompt, "elsewhere") || !strings.Contains(prompt, "Revision.Source") {
		t.Fatal(prompt, err)
	}
	var payload struct {
		Revision artifactRevision
		User     string
	}
	if err := json.Unmarshal([]byte(strings.SplitN(prompt, "\n", 2)[1]), &payload); err != nil || payload.Revision != *r.Revision || payload.User != *r.Text {
		t.Fatal(payload, err)
	}
	for _, bad := range []artifactRevision{
		{artifactRef{Turn: other}, "html", "other"}, {artifactRef{Turn: id, Block: -1}, "html", ""},
		{artifactRef{Turn: id, Block: 16}, "html", ""}, {artifactRef{Turn: id}, "html\nignore", ""},
		{artifactRef{Turn: id}, "html", strings.Repeat("a", (128<<10)+1)},
	} {
		x := r
		x.Revision = &bad
		if _, err := s.chat(ctx, x); err == nil {
			t.Fatal("accepted invalid target")
		}
	}
	r.Action = "chatSend"
	if _, err := s.handle(ctx, r); err != nil {
		t.Fatal(err)
	}
	c = waitChat(t, s, "completed")
	if trace(t, "stdin") != prompt || c.latest().Revision == nil || c.latest().Revision.artifactRef != panel.artifactRef || c.latest().Revision.Source != "" {
		t.Fatal("revision prompt/edge", c.latest())
	}
	reopened := &session{project: s.project}
	defer reopened.shutdown()
	c, err = reopened.conversation(ctx, "main", 0)
	if err != nil || c.Panel == nil || *c.Panel != *panel || !c.More {
		t.Fatal("panel restore", c, err)
	}
	family, err := reopened.artifactFamily(ctx, "main", c.latest().ID, c.Turns[0].ID)
	if err != nil || len(family) != 1 || family[0].ID != id {
		t.Fatal("load earlier source", family, err)
	}
	family, err = reopened.artifactFamily(ctx, "main", id, c.latest().ID+1)
	if err != nil || len(family) != 2 || family[0].ID != c.latest().ID || family[1].ID != id {
		t.Fatal("load descendants", family, err)
	}
	if _, err := reopened.artifactFamily(ctx, "another", id, c.latest().ID+1); err == nil {
		t.Fatal("cross-thread lookup")
	}
	if err := reopened.savePanel(ctx, "another", panel); err == nil {
		t.Fatal("cross-thread panel")
	}
	if strings.Contains(c.prompt("", "next", nil, 0), "Original") || strings.Contains(s.respond(`{"Action":"snapshot","Thread":"main"}`), "Original") {
		t.Fatal("replayed older source")
	}
}
