package sac

import (
	"strings"
	"testing"
)

func TestLocalThreadLifecycle(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	owner := openTest(t, dir, "user")
	settings := ThreadSettings{Description: "  decision log  ", Pinned: true}
	if id, err := owner.SaveThread(ctx, "notes", settings, true, nil); err != nil || id != 0 {
		t.Fatal(id, err)
	}
	reader, err := Open(dir, "codex", true)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	view := func(preview bool) Activity {
		t.Helper()
		v, err := reader.ReadActivity(ctx, "main", preview, &DesktopPage{})
		if err != nil || len(v.Threads) != 2 {
			t.Fatal(v, err)
		}
		return v
	}
	v := view(true)
	n := v.Threads[0]
	if n.Name != "notes" || n.Head != 0 || !n.Pinned || n.Description != "decision log" || n.Version != 1 || v.Inbox.New != 0 || v.Pending != 0 {
		t.Fatal(v)
	}
	if view(false).Threads[0].Description != "" {
		t.Fatal("metadata view exposed local description")
	}
	if _, err := reader.SaveThread(ctx, "notes", n.ThreadSettings, false, nil); err == nil {
		t.Fatal("reader edited settings")
	}
	if _, err := owner.SaveThread(ctx, "notes", ThreadSettings{Archived: true, Version: 1}, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.SaveThread(ctx, "notes", n.ThreadSettings, false, nil); err == nil {
		t.Fatal("stale edit succeeded")
	}
	if _, err := owner.Publish(ctx, Publish{Thread: "notes", Kind: "decision", Text: "shared"}); err != nil {
		t.Fatal(err)
	}
	v = view(true)
	n = v.Threads[1]
	if !n.Archived || n.Pinned || n.Head != 1 || n.Version != 2 || v.Inbox.New != 1 {
		t.Fatal(v)
	}
	if _, err := owner.SaveThread(ctx, "notes", ThreadSettings{Version: n.Version}, false, nil); err != nil {
		t.Fatal(err)
	}
	if n := view(true).Threads[1]; n.Archived || n.Version != 3 || n.Head != 1 {
		t.Fatal(n)
	}
	if page, err := reader.Resume(ctx, Resume{Thread: "notes"}); err != nil || len(page.Entries) != 1 || page.Entries[0].Text != "shared" {
		t.Fatal(page, err)
	}
}

func TestThreadCreationGuards(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	s := openTest(t, dir, "user")
	if _, err := openTest(t, dir, "codex").SaveThread(ctx, "notes", ThreadSettings{}, true, nil); err == nil {
		t.Fatal("agent edited settings")
	}
	if _, err := s.SaveThread(ctx, "csv-codex", ThreadSettings{}, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateWorkflow(ctx, samplePlan()); err == nil {
		t.Fatal("workflow reused a named empty thread")
	}
	if count, err := s.DraftCount(ctx); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	if _, err := s.Publish(ctx, Publish{Thread: "published", Kind: "message", Text: "public"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Propose(ctx, Publish{Thread: "pending", Kind: "message", Text: "draft"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"main", "csv-codex", "published", "pending", "Bad name", ""} {
		if _, err := s.SaveThread(ctx, name, ThreadSettings{}, true, nil); err == nil {
			t.Fatalf("created %q", name)
		}
	}
	for _, invalid := range []ThreadSettings{{Archived: true}, {Description: strings.Repeat("字", 241)}, {Version: -1}} {
		if _, err := s.SaveThread(ctx, "main", invalid, false, nil); err == nil {
			t.Fatal(invalid)
		}
	}
	if _, err := s.SaveThread(ctx, "published", ThreadSettings{Pinned: true}, false, nil); err != nil {
		t.Fatal(err)
	}
}

func TestBranchDraftAtomicAndPrivate(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	s, agent := openTest(t, dir, "user"), openTest(t, dir, "codex")
	copy := strings.Repeat("字", 1500)
	if _, err := s.SaveThread(ctx, "branch", ThreadSettings{}, true, &copy); err == nil {
		t.Fatal("oversized draft saved")
	}
	copy = "From #main r3 · claude (handoff)\nOriginal text"
	id, err := s.SaveThread(ctx, "branch", ThreadSettings{Description: "private"}, true, &copy)
	if err != nil || id == 0 {
		t.Fatal(id, err)
	}
	if page, err := agent.Resume(ctx, Resume{Thread: "branch"}); err != nil || page.Head != 0 || len(page.Entries) != 0 {
		t.Fatal(page, err)
	}
	if hits, err := agent.Find(ctx, Find{}); err != nil || len(hits.Entries) != 0 {
		t.Fatal(hits, err)
	}
	d, err := s.Drafts(ctx, id)
	if err != nil || len(d) != 1 || d[0].Agent != "user" || d[0].Text != copy || d[0].Base != 0 || d[0].Kind != "message" || d[0].To != "" {
		t.Fatal(d, err)
	}
	approved := "Edited before sharing"
	e, err := s.Resolve(ctx, d[0], &approved)
	if err != nil || e.Rev != 1 || e.Text != approved || e.Thread != "branch" {
		t.Fatal(e, err)
	}
}

func TestLocalDisplayNameOnLegacyThread(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	s := openTest(t, dir, "user")
	if _, err := s.db.Exec(`CREATE TABLE desktop_threads(name TEXT PRIMARY KEY, description TEXT NOT NULL,
		pinned INTEGER NOT NULL, archived INTEGER NOT NULL, version INTEGER NOT NULL);
		INSERT INTO desktop_threads VALUES ('plan','notes',1,0,3)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Publish(ctx, Publish{Thread: "plan", Kind: "message", Text: "shared"}); err != nil {
		t.Fatal(err)
	}
	reader, err := Open(dir, "local", true)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	read := func(preview bool) ThreadSummary {
		t.Helper()
		v, err := reader.ReadActivity(ctx, "plan", preview, &DesktopPage{})
		if err != nil || len(v.Threads) != 2 || v.Threads[0].Name != "plan" || v.Head != 1 || v.Pending != 0 {
			t.Fatal(v, err)
		}
		return v.Threads[0]
	}
	settings := read(true).ThreadSettings
	if settings.DisplayName != "" || settings.Description != "notes" || settings.Version != 3 {
		t.Fatal(settings)
	}
	for _, label := range []string{"two\nlines", strings.Repeat("x", 81), "a\x00b"} {
		settings.DisplayName = label
		if _, err := s.SaveThread(ctx, "plan", settings, false, nil); err == nil {
			t.Fatal(label)
		}
	}
	settings.DisplayName = "  Launch plan  "
	if _, err := s.SaveThread(ctx, "plan", settings, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveThread(ctx, "plan", settings, false, nil); err == nil {
		t.Fatal("stale rename")
	}
	if read(false).DisplayName != "" {
		t.Fatal("local name leaked to metadata view")
	}
	newSettings := read(true).ThreadSettings
	if newSettings.DisplayName != "Launch plan" || newSettings.Description != "notes" || !newSettings.Pinned || newSettings.Version != 4 {
		t.Fatal(newSettings)
	}
	newSettings.DisplayName = ""
	if _, err := s.SaveThread(ctx, "plan", newSettings, false, nil); err != nil || read(true).DisplayName != "" {
		t.Fatal(err)
	}
}
