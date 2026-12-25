package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hysp-tech/ghostplex/internal/project"
	"github.com/hysp-tech/ghostplex/internal/sac"
)

func workspaceFixture(t *testing.T) (*session, *sac.Store) {
	t.Helper()
	s, agent := fixture(t)
	if err := s.startRegistry(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.registry.Close() })
	return s, agent
}

func workspaceCall(t *testing.T, s *session, r request) any {
	t.Helper()
	r.Scope = s.spaceID()
	out, err := s.handle(t.Context(), r)
	if err != nil {
		t.Fatalf("%s: %v", r.Action, err)
	}
	return out
}

func TestWorkspaceLifecycle(t *testing.T) {
	ctx := t.Context()
	s, a := workspaceFixture(t)
	original := s.project
	id := s.spaceID()
	if _, err := a.Publish(ctx, sac.Publish{Thread: "main", Kind: "message", Text: "existing context"}); err != nil {
		t.Fatal(err)
	}
	if p, err := project.WorkspaceProject(original.Root, false); err != nil || p != original {
		t.Fatal(p, err)
	}
	if _, err := s.handle(ctx, request{Action: "createWorkspace", Scope: id, Token: "untrusted", Workspace: workspaceSettings{Name: "X"}}); err == nil {
		t.Fatal("accepted arbitrary folder")
	}
	s.pickedFolder, s.folderToken = original.Root, "pick"
	if _, err := s.handle(ctx, request{Action: "createWorkspace", Scope: id, Token: "pick", Workspace: workspaceSettings{Name: "Duplicate"}}); err == nil {
		t.Fatal("duplicate root")
	}
	s.pickedFolder = t.TempDir()
	linked := workspaceCall(t, s, request{Action: "createWorkspace", Token: "pick", Workspace: workspaceSettings{Name: "Linked"}}).(string)
	w, err := s.workspaceByID(ctx, linked)
	if err != nil || w.Folder == "" {
		t.Fatal(w, err)
	}
	second := workspaceCall(t, s, request{Action: "createWorkspace", Workspace: workspaceSettings{Name: " Notes ", Color: "rose", Icon: "✦", Harness: "claude"}}).(string)
	s.current = &review{Token: "old"}
	s.jobs = map[string]*job{"codex": {done: make(chan runStatus, 1)}}
	change := request{Action: "switchWorkspace", Scope: id, Destination: second}
	if _, err := s.handle(ctx, change); err == nil || s.project != original || s.current == nil {
		t.Fatal("switched with running job")
	}
	if _, err := s.handle(ctx, request{Scope: id, Action: "transferChat", Mode: "move"}); err == nil || !strings.Contains(err.Error(), "current run") {
		t.Fatal("transfer should wait for workspace to become idle", err)
	}
	s.jobs = nil
	s.discovery = &discoveryJob{done: make(chan discoveryResult, 1)}
	s.discovery.done <- discoveryResult{}
	s.signIn = &signInJob{done: make(chan string, 1)}
	s.signIn.done <- ""
	v := workspaceCall(t, s, change).(view)
	if v.Project != "Notes" || v.WorkspaceID != second || v.Head != 0 || v.Conversation == nil || len(v.Workspaces) != 3 || v.Workspaces[2].Folder != "" || s.current != nil || s.folderToken != "" {
		t.Fatal(v)
	}
	if _, err := s.handle(ctx, request{Action: "createThread", Thread: "wrong", Scope: id}); !errors.Is(err, workspaceChanged) {
		t.Fatal("stale request", err)
	}
	edit := request{Action: "editWorkspace", Scope: second, WorkspaceVersion: 1, Destination: id, Workspace: workspaceSettings{Name: "Renamed", Archived: true}}
	workspaceCall(t, s, edit)
	if _, err := s.handle(ctx, edit); !errors.Is(err, workspaceChanged) {
		t.Fatal("stale edit", err)
	}
	if _, err := s.handle(ctx, request{Action: "switchWorkspace", Scope: second, Destination: id}); err == nil {
		t.Fatal("opened archived workspace")
	}
	edit.WorkspaceVersion++
	edit.Workspace.Archived = false
	workspaceCall(t, s, edit)
	v = workspaceCall(t, s, request{Action: "switchWorkspace", Destination: id}).(view)
	if s.project != original || v.Head != 1 || v.Project != "Renamed" {
		t.Fatal(v)
	}
	other := session{project: original}
	if err := other.startRegistry(ctx); err != nil {
		t.Fatal(err)
	}
	defer other.registry.Close()
	all, err := other.workspaces(ctx)
	if err != nil || len(all) != 3 || all[0].Name != "Renamed" {
		t.Fatal(all, err)
	}
	if _, err := os.Stat(filepath.Join(original.Space, chatFile)); !os.IsNotExist(err) {
		t.Fatal("created private database on browse")
	}
}

func TestWorkspacePrompt(t *testing.T) {
	s, _ := workspaceFixture(t)
	ctx := t.Context()
	id := s.spaceID()
	ws := workspaceSettings{Name: "Research", Instructions: "Be brief", Memory: "opt-in secret"}
	workspaceCall(t, s, request{Action: "editWorkspace", Destination: id, WorkspaceVersion: 1, Workspace: ws})
	text := "Question"
	r := request{Action: "chatPreview", Thread: "main", Client: "codex", Scope: id, WorkspaceVersion: 1, Text: &text}
	if _, err := s.handle(ctx, r); !errors.Is(err, workspaceChanged) {
		t.Fatal(err)
	}
	r.WorkspaceVersion++
	if p := workspaceCall(t, s, r).(string); !strings.Contains(p, ws.Instructions) || strings.Contains(p, ws.Memory) {
		t.Fatal(p)
	}
	r.IncludeMemory = true
	if p := workspaceCall(t, s, r).(string); !strings.Contains(p, ws.Memory) {
		t.Fatal(p)
	}
	other := workspaceCall(t, s, request{Action: "createWorkspace", Workspace: workspaceSettings{Name: "Other"}}).(string)
	v := workspaceCall(t, s, request{Action: "switchWorkspace", Destination: other}).(view)
	if w := v.Workspaces[0]; w.ID != id || w.Instructions != "" || w.Memory != "" {
		t.Fatal("sidebar included inactive workspace notes")
	}
	if w := workspaceCall(t, s, request{Action: "readWorkspace", Destination: id}).(workspaceRecord); w.workspaceSettings != ws {
		t.Fatal("inactive edit must preserve notes", w)
	}
	r.WorkspaceVersion = 1
	if p := workspaceCall(t, s, r).(string); strings.Contains(p, ws.Instructions) || strings.Contains(p, ws.Memory) {
		t.Fatal(p)
	}
}

func workspaceTurn(t *testing.T, s *session, thread string, parent int64) int64 {
	t.Helper()
	q := "private search_100%"
	r := request{Thread: thread, Client: "codex", Text: &q, Pin: "note", Base: parent}
	if parent != 0 {
		r.Revision = &artifactRevision{artifactRef: artifactRef{Turn: parent}, Language: "html"}
	}
	db, id, err := s.beginChat(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = finishChat(db, id, "completed", "```html\n<h1>demo</h1>\n```", nil); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestWorkspaceTransfer(t *testing.T) {
	ctx := t.Context()
	s, a := workspaceFixture(t)
	id := s.spaceID()
	other := workspaceCall(t, s, request{Action: "createWorkspace", Workspace: workspaceSettings{Name: "Other"}}).(string)
	if _, err := a.Publish(ctx, sac.Publish{Thread: "topic", Kind: "message", Text: "shared public"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Propose(ctx, sac.Publish{Thread: "topic", Kind: "message", Base: 1, Text: "pending draft"}); err != nil {
		t.Fatal(err)
	}
	one := workspaceTurn(t, s, "topic", 0)
	two := workspaceTurn(t, s, "topic", one)
	workspaceCall(t, s, request{Action: "resourceSelect", Thread: "topic", Resource: resource{ID: "linked"}, Mode: "pin"})
	if err := s.savePanel(ctx, "topic", &artifactPanel{artifactRef: artifactRef{Turn: two}, Width: 48, Open: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.saveTools(ctx, request{Thread: "topic", Client: "codex", Tools: toolPolicy{Mode: "research", Web: true}}); err != nil {
		t.Fatal(err)
	}
	for term, want := range map[string]bool{"SEARCH_100%": true, "100_": false, "shared public": true, "pending draft": false} {
		hits, err := s.searchWorkspace(ctx, term)
		if err != nil || hits["topic"] != want {
			t.Fatal(term, hits, err)
		}
	}
	r := request{Scope: id, Action: "transferChat", Mode: "copy", Thread: "topic", NewThread: "clone", Destination: id, Base: two}
	workspaceCall(t, s, r)
	c, err := s.conversation(ctx, "clone", 0)
	if err != nil || len(c.Resources.Selected) != 0 || len(c.Turns) != 2 || c.Tools.Web || c.Pin != "note" || c.Turns[0].ID <= two || c.latest().Revision.Turn != c.Turns[0].ID || c.Panel.Turn != c.latest().ID {
		t.Fatal(c, err)
	}
	// Preexisting turns in a destination can have overlapping IDs.
	workspaceCall(t, s, request{Action: "switchWorkspace", Destination: other})
	workspaceTurn(t, s, "main", 0)
	workspaceCall(t, s, request{Action: "createThread", Thread: "taken"})
	workspaceCall(t, s, request{Action: "switchWorkspace", Destination: id})
	r.Destination = other
	r.Mode = "move"
	r.NewThread = "taken"
	if _, err := s.handle(ctx, r); err == nil {
		t.Fatal("overwrote thread")
	}
	r.NewThread = "target"
	r.Base = one
	if _, err := s.handle(ctx, r); err == nil {
		t.Fatal("moved after stale preview")
	}
	c, err = s.conversation(ctx, "topic", 0)
	if err != nil || c.Resources.Selected["linked"] != "pin" || len(c.Turns) != 2 || !c.Tools.Web {
		t.Fatal(c, err)
	}
	r.Base = two
	workspaceCall(t, s, r)
	v := workspaceCall(t, s, request{Action: "snapshot", Private: true, Thread: "topic"}).(view)
	if len(v.Conversation.Resources.Selected) != 0 || len(v.Conversation.Turns) != 0 || v.Head != 1 || v.Pending != 1 || v.Conversation.Panel != nil {
		t.Fatal(v)
	}
	v = workspaceCall(t, s, request{Action: "switchWorkspace", Destination: other, Thread: "target"}).(view)
	c = v.Conversation
	if v.Head != 0 || v.Pending != 0 || len(c.Resources.Selected) != 0 || len(c.Turns) != 2 || c.Tools != (toolPolicy{}) || c.latest().Revision.Turn != c.Turns[0].ID || c.Panel.Turn != c.latest().ID {
		t.Fatal(v, c)
	}
	last := c.latest().ID
	workspaceCall(t, s, request{Action: "transferChat", Mode: "move", Destination: id, Thread: "target", NewThread: "back", Base: last, Settings: sac.ThreadSettings{Version: 1}})
	if newID := workspaceTurn(t, s, "main", 1); newID <= last {
		t.Fatal("reused moved turn ID", newID)
	}
	v = workspaceCall(t, s, request{Action: "snapshot", Thread: "main"}).(view)
	if len(v.Threads) != 2 {
		t.Fatal(v.Threads)
	}
}

func TestWorkspaceFirstLaunchAndLegacyHome(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GHOSTPLEX_HOME", "")
	legacy := filepath.Join(t.TempDir(), ".agent-whisper")
	t.Setenv("AGENT_WHISPER_HOME", legacy)
	p, err := defaultWorkspace()
	if err != nil {
		t.Fatal(err)
	}
	home, err := filepath.EvalSymlinks(legacy)
	if err != nil || !privateRoot(p.Root, home) || filepath.Dir(p.Space) != filepath.Join(home, "projects") {
		t.Fatal(p, err)
	}
	t.Chdir(p.Root)
	if found, err := project.Locate(false); err != nil || found != p {
		t.Fatal(found, err)
	}
	s := session{project: p}
	if err := s.startRegistry(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer s.registry.Close()
	if reopened, err := defaultWorkspace(); err != nil || reopened != p {
		t.Fatal(reopened, err)
	}
	if _, err := project.WorkspaceProject(p.Space, true); err == nil {
		t.Fatal("linked private data directory")
	}
}
