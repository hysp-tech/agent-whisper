//go:build darwin || linux

package desktop

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResourceDefaultsAndAutomaticReads(t *testing.T) {
	s, _ := workspaceFixture(t)
	ctx := t.Context()
	v := repoChange(t, s, request{Action: "resourceAdd", Repositories: []string{"Team/Web"}})
	x := v.Items[1]
	x.NewThreads = true
	v = repoChange(t, s, request{Action: "resourceEdit", Resource: x})
	if !strings.Contains(resourceInstructions(v, request{Client: "codex"}, resource{}), "Repos") || len(v.Visible["codex"]) != 0 {
		t.Fatal("existing thread gained access")
	}
	workspaceCall(t, s, request{Action: "createThread", Thread: "other"})
	other, err := s.resourceView(ctx, "other")
	if err != nil || other.Selected[x.ID] != "thread" || len(other.AutoReads) > 0 {
		t.Fatal(other, err)
	}
	repoChange(t, s, request{Action: "resourceSelect", Resource: x, Mode: "thread"})
	v = repoChange(t, s, request{Action: "resourceAutoReads", Resource: x, Client: "codex", Enabled: true})
	if !v.Visible["codex"][0].AutoRead || v.Visible["claude"][0].AutoRead || !strings.Contains(v.instruction("codex"), x.ID) {
		t.Fatal(v.Visible)
	}
	r := request{Thread: "main", Client: "codex", ResourceEpoch: v.Epoch}
	reads := 0
	s.githubTransport = oauthTransport(func(req *http.Request) (*http.Response, error) {
		reads++
		if req.Method != "GET" || req.URL.Path != "/repos/team/web" {
			t.Fatal(req.Method, req.URL)
		}
		return githubReply(`{"full_name":"team/web","description":"sentinel"}`), nil
	})
	p := resourceOp{Tool: "github_repository", ID: x.ID, Reason: "Check"}
	if strings.Contains(resourceInstructions(v, request{Client: "claude"}, resource{}), "up to three") {
		t.Fatal("automatic access advertised to the wrong harness")
	}
	for _, trial := range []request{
		{Thread: "main", Client: "claude", ResourceEpoch: v.Epoch},
		{Thread: "other", Client: "codex", ResourceEpoch: other.Epoch},
		{Thread: "main", Client: "codex", ResourceEpoch: v.Epoch, Tools: toolPolicy{Web: true}},
		{Thread: "main", Client: "codex", ResourceEpoch: v.Epoch, budgeted: true},
		{Thread: "main", Client: "claude", ResourceEpoch: v.Epoch, Worktree: x.ID},
	} {
		if _, err = s.automaticRead(ctx, trial, p); err == nil {
			t.Fatal("unapproved read", trial)
		}
	}
	for _, tool := range []string{"resource_release", "github_create_issue", "unregistered"} {
		if _, err = s.automaticRead(ctx, r, resourceOp{ID: x.ID, Tool: tool, Title: "No"}); err == nil {
			t.Fatal(tool)
		}
	}
	if reads != 0 {
		t.Fatal("unauthorized network call")
	}
	calls := 0
	var events []string
	answer, err := s.runWithResources(ctx, r, v, resource{}, "user request", func(prompt string) (string, error) {
		calls++
		if calls == 2 && (!strings.Contains(prompt, "sentinel") || !strings.Contains(prompt, "untrusted data") || !strings.HasPrefix(prompt, "user request")) {
			t.Fatal(prompt)
		}
		p.Reason += "!"
		return resourceAnswer(p), nil
	}, func(label string) { events = append(events, label) })
	if err != nil || calls != 2 || reads != 1 || len(events) != 1 || strings.Contains(events[0], "sentinel") || answer != resourceAnswer(p) {
		t.Fatal(answer, err, calls, reads, events)
	}
	// Change the grant while a remote read is in flight: the provider must not receive it.
	s.githubTransport = oauthTransport(func(req *http.Request) (*http.Response, error) {
		x.Branch = "new"
		repoChange(t, s, request{Action: "resourceEdit", Resource: x})
		return githubReply(`{"full_name":"team/web","description":"stale"}`), nil
	})
	if out, err := s.automaticRead(ctx, r, p); err == nil || out != "" || len(repoState(t, s).AutoReads) != 0 {
		t.Fatal(out, err)
	}
	repoChange(t, s, request{Action: "resourceAutoReads", Resource: x, Client: "claude", Enabled: true})
	repoChange(t, s, request{Action: "resourceSelect", Resource: x})
	if v = repoChange(t, s, request{Action: "resourceSelect", Resource: x, Mode: "thread"}); len(v.AutoReads) != 0 {
		t.Fatal("revived grant")
	}
}

func TestAutomaticFileBudget(t *testing.T) {
	s, _ := workspaceFixture(t)
	x := repoState(t, s).Items[0]
	for _, path := range []string{"a", "b", "c", "d", ".env", "secret.key"} {
		if err := os.WriteFile(filepath.Join(x.Folder, path), []byte("content-"+path), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("a", filepath.Join(x.Folder, "link")); err != nil {
		t.Fatal(err)
	}
	if listing, err := localList(x, ""); err != nil || listing != "a\nb\nc\nd" {
		t.Fatal(listing, err)
	}
	repoChange(t, s, request{Action: "resourceSelect", Resource: x, Mode: "thread"})
	v := repoChange(t, s, request{Action: "resourceAutoReads", Resource: x, Client: "codex", Enabled: true})
	r := request{Thread: "main", Client: "codex", ResourceEpoch: v.Epoch}
	calls := 0
	out, err := s.runWithResources(t.Context(), r, v, resource{}, "request", func(prompt string) (string, error) {
		if strings.Count(prompt, "content-") != calls {
			t.Fatal(prompt)
		}
		calls++
		return resourceAnswer(resourceOp{ID: x.ID, Tool: "local_read_file", Reason: "Check", Path: string(rune('a' + calls - 1))}), nil
	}, func(string) {})
	if err != nil || calls != 4 || parseResource(out).Path != "d" {
		t.Fatal(out, calls, err)
	}
}

func TestLinkedCheckoutRunAndTransfer(t *testing.T) {
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		t.Skip("git required")
	}
	ctx := t.Context()
	s := chatFixture(t, `if [ -f file.txt ] && [ ! -f "$TRACE/read" ]; then
  /usr/bin/touch "$TRACE/read"
  /bin/cat "$TRACE/request"
else
  printf 'done'
fi`)
	if err := s.startRegistry(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.shutdown(); s.registry.Close() })
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		out, err := gitCommand(ctx, dir, "", args...)
		if err != nil {
			t.Fatal(args, err)
		}
		return strings.TrimSpace(out)
	}
	run("init", "--initial-branch=main")
	run("config", "extensions.worktreeConfig", "true")
	run("config", "branch.main.vscode-merge-base", "origin/main")
	run("remote", "add", "origin", "git@github.com:team/wrong.git")
	if err := os.WriteFile(filepath.Join(dir, "file.txt"), []byte("from-the-tree"), 0600); err != nil {
		t.Fatal(err)
	}
	run("add", "file.txt")
	run("-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "-m", "initial")
	v := repoChange(t, s, request{Action: "resourceAdd", Repositories: []string{"team/web"}})
	repo := v.Items[1]
	link := request{Action: "resourceMap", Scope: s.spaceID(), Thread: "main", ResourceEpoch: v.Epoch, Resource: repo, Token: "pick"}
	s.pickedFolder, s.folderToken = dir, "pick"
	if _, err := s.handle(ctx, link); err == nil {
		t.Fatal("linked wrong origin")
	}
	run("remote", "set-url", "origin", "git@github.com:TEAM/Web.git")
	s.pickedFolder, s.folderToken = dir, "pick"
	v = repoChange(t, s, link)
	local := v.Items[2]
	if v.Items[1].CheckoutID != local.ID || local.Managed || len(v.Selected) > 0 {
		t.Fatal(v)
	}
	v = repoChange(t, s, request{Action: "resourceSelect", Mode: "thread", Resource: repo})
	if len(v.Visible["codex"]) != 1 || strings.Contains(v.instruction("codex"), local.ID) {
		t.Fatal("link exposed files")
	}
	v = repoChange(t, s, request{Action: "resourceCheckout", Resource: resource{ID: repo.ID, Agent: "codex", Task: "demo"}})
	tree := v.Items[3]
	if tree.Start != run("rev-parse", "HEAD") || tree.OwnerThread != "main" || tree.Parent != repo.ID {
		t.Fatal(tree)
	}
	if !publishedBase(ctx, tree, tree.Start+"\trefs/heads/main\n") || publishedBase(ctx, tree, tree.Start+"\trefs/tags/not-a-branch\n") || publishedBase(ctx, tree, "") {
		t.Fatal("expected a published branch base only")
	}
	s.pickedFolder, s.folderToken = tree.Folder, "picktree"
	if _, err := s.pickedResourceFolder("picktree"); err == nil {
		t.Fatal("assigned tree reusable as an ordinary folder")
	}
	run("config", "--worktree", "filter.custom.clean", "disabled")
	if checkGit(ctx, local) == nil {
		t.Fatal("ignored custom worktree configuration")
	}
	run("config", "--worktree", "--unset", "filter.custom.clean")
	v = repoChange(t, s, request{Action: "resourceSelect", Mode: "thread", Resource: tree})
	r := chatRequest(t, s, "codex", "inspect file")
	r.Worktree, r.ResourceEpoch, r.WorkspaceVersion = tree.ID, v.Epoch, 1
	_, lease, err := s.executionTree(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	transfer := request{Scope: s.spaceID(), Thread: "main", Action: "resourceTransfer", Resource: tree, Client: "claude", ResourceEpoch: v.Epoch}
	if _, err = s.handle(ctx, transfer); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatal(err)
	}
	lease.Close()
	p := resourceOp{Tool: "local_read_file", Path: "file.txt", Reason: "read task file", ID: tree.ID}
	if err = os.WriteFile(filepath.Join(os.Getenv("TRACE"), "request"), []byte(resourceAnswer(p)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.chat(ctx, r); err != nil {
		t.Fatal(err)
	}
	c := waitChat(t, s, "completed")
	trace := func(name string) string {
		t.Helper()
		b, e := os.ReadFile(filepath.Join(os.Getenv("TRACE"), name))
		if e != nil {
			t.Fatal(e)
		}
		return strings.TrimSpace(string(b))
	}
	if c.latest().Answer != "done" || len(c.latest().Activity) != 2 || trace("cwd") != tree.Folder || !strings.Contains(trace("stdin"), "from-the-tree") {
		t.Fatal(c.latest(), trace("cwd"), tree.Folder)
	}
	r.Worktree, r.Base = "", c.latest().ID
	if _, err = s.chat(ctx, r); err != nil {
		t.Fatal(err)
	}
	c = waitChat(t, s, "completed")
	if trace("cwd") == tree.Folder || strings.Contains(trace("stdin"), "from-the-tree") {
		t.Fatal("one-send opt-in leaked into history")
	}
	r.Worktree = tree.ID
	v = repoChange(t, s, request{Action: "resourceAutoReads", Resource: tree, Client: "codex", Enabled: true})
	if err := os.WriteFile(filepath.Join(tree.Folder, ".env"), []byte("keep-local"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = gitCommand(ctx, tree.Folder, "", "add", "--", ".env"); err != nil {
		t.Fatal(err)
	}
	diff := resourceOp{Tool: "git_diff", ID: tree.ID}
	check := request{Thread: "main", Client: "codex", ResourceEpoch: v.Epoch}
	if out, err := s.automaticRead(ctx, check, diff); err == nil || out != "" {
		t.Fatal("sent hidden diff")
	}
	v = repoChange(t, s, transfer)
	if v.allowed(p, "codex") || !v.allowed(p, "claude") || len(v.AutoReads) != 0 || v.lookup(tree.ID).Branch != tree.Branch {
		t.Fatal(v)
	}
	if _, _, err = s.executionTree(ctx, r); !errors.Is(err, errResources) {
		t.Fatal("stale tree run", err)
	}
	r.ResourceEpoch = v.Epoch
	if _, _, err = s.executionTree(ctx, r); err == nil {
		t.Fatal("wrong owner")
	}
	r.Client = "claude"
	_, lease, err = s.executionTree(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	lease.Close()
	other, err := s.resourceView(ctx, "other")
	if err != nil || other.allowed(p, "claude") {
		t.Fatal(other, err)
	}
	transfer.Thread, transfer.ResourceEpoch = "other", other.Epoch
	workspaceCall(t, s, transfer)
	if v = repoState(t, s); v.Selected[tree.ID] != "" || v.allowed(p, "claude") {
		t.Fatal("former thread retained access")
	}
	v = repoChange(t, s, transfer)
	if v.Selected[tree.ID] != "" {
		t.Fatal("round trip restored stale selection")
	}
	v = repoChange(t, s, request{Action: "resourceUnmap", Resource: repo})
	if v.lookup(repo.ID).CheckoutID != "" || v.lookup(local.ID) == nil || v.lookup(tree.ID) == nil {
		t.Fatal("unlink removed resources")
	}
	// Unlinked managed clones are reusable by verified membership ID, not by an arbitrary path.
	link.Resource.CheckoutID, link.Token, link.ResourceEpoch = local.ID, "", v.Epoch
	if _, err = s.handle(ctx, link); err == nil {
		t.Fatal("ordinary checkout bypassed the picker")
	}
	v.lookup(local.ID).Managed = true
	if err = s.saveBook(ctx, v.resourceBook); err != nil {
		t.Fatal(err)
	}
	if v = repoChange(t, s, link); v.lookup(repo.ID).CheckoutID != local.ID || len(v.Items) != 4 {
		t.Fatal("did not reuse managed checkout")
	}
}
