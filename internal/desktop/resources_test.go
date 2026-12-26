package desktop

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func repoState(t *testing.T, s *session) *resourceView {
	t.Helper()
	return workspaceCall(t, s, request{Action: "resources", Thread: "main"}).(*resourceView)
}

func repoChange(t *testing.T, s *session, r request) *resourceView {
	t.Helper()
	r.Thread = "main"
	r.ResourceEpoch = repoState(t, s).Epoch
	workspaceCall(t, s, r)
	return repoState(t, s)
}

func resourceAnswer(p resourceOp) string {
	raw, _ := json.Marshal(p)
	return "```ghostplex-resource\n" + string(raw) + "\n```"
}

func repoProposal(t *testing.T, s *session, p resourceOp) request {
	t.Helper()
	ctx := t.Context()
	text := "Please review"
	v := repoState(t, s)
	db, id, err := s.beginChat(ctx, request{Thread: "main", Text: &text, Client: "codex", ResourceEpoch: v.Epoch})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = finishChat(db, id, "completed", resourceAnswer(p), nil); err != nil {
		t.Fatal(err)
	}
	return request{Scope: s.spaceID(), Action: "resourceReview", ResourceEpoch: v.Epoch, Thread: "main", ID: id}
}

func reviewedRepo(t *testing.T, s *session, p resourceOp) request {
	t.Helper()
	r := repoProposal(t, s, p)
	plan := workspaceCall(t, s, r).(resourceReview)
	r.Action = "resourceRun"
	r.Token = plan.Token
	r.Mode = "once"
	return r
}

func TestResourceMembershipAndSelection(t *testing.T) {
	s, _ := workspaceFixture(t)
	ctx := t.Context()
	v := repoState(t, s)
	if len(v.Items) != 1 || v.Items[0].Folder != s.project.Root || v.instruction("codex") != "" {
		t.Fatal(v)
	}
	for _, bad := range []string{"../two", "a/b/c", "a/..", "https://github.com.evil.org/a/b", "https://secret@github.com/a/b", "https://github.com/a/b?token=abc", "https://github.com/a%2fb", "file:///repo", "-foo/bar"} {
		if _, err := normalizeRepo(bad); err == nil {
			t.Fatal(bad)
		}
	}
	if _, err := s.handle(ctx, request{Scope: s.spaceID(), Thread: "main", Action: "resourceAdd", Token: "forged"}); err == nil {
		t.Fatal("untrusted path")
	}
	v = repoChange(t, s, request{Action: "resourceAdd", Repositories: []string{"Team/web", "https://github.com/Team/api.git"}})
	if len(v.Items) != 3 || v.Items[2].Name != "team/api" || v.instruction("claude") != "" {
		t.Fatal(v)
	}
	x := v.Items[1]
	v = repoChange(t, s, request{Action: "resourceSelect", Resource: x, Mode: "pin"})
	before := v.Epoch
	for _, agent := range []string{"codex", "claude", "cursor"} {
		r := request{Action: "chatPreview", Thread: "main", Client: agent, ResourceEpoch: v.Epoch, WorkspaceVersion: 1}
		text := "Review"
		r.Text = &text
		prompt, err := s.chat(ctx, r)
		if err != nil || !strings.Contains(prompt, "team/web") || strings.Contains(prompt, "team/api") || strings.Contains(prompt, s.project.Root) {
			t.Fatal(err, prompt)
		}
	}
	other, err := s.resourceView(ctx, "other")
	if err != nil || len(other.Selected) != 0 {
		t.Fatal(other, err)
	}
	if v.allowed(resourceOp{ID: x.ID, Tool: "resource_release"}, "codex") {
		t.Fatal("pin released")
	}
	v = repoChange(t, s, request{Action: "resourceRemove", Resource: x})
	if len(v.Selected) != 0 {
		t.Fatal("removed grant retained")
	}
	if _, err = s.handle(ctx, request{Scope: s.spaceID(), Thread: "main", Action: "resourcePolicy", Mode: "auto", ResourceEpoch: before}); err == nil {
		t.Fatal("stale change")
	}
	first := s.spaceID()
	second := workspaceCall(t, s, request{Action: "createWorkspace", Workspace: workspaceSettings{Name: "Other"}}).(string)
	workspaceCall(t, s, request{Action: "switchWorkspace", Destination: second})
	if len(repoState(t, s).Items) != 0 {
		t.Fatal("leaked workspace")
	}
	v = repoChange(t, s, request{Action: "resourceAdd", Repositories: []string{"team/api"}})
	y := v.Items[0]
	y.Permission = "write"
	repoChange(t, s, request{Action: "resourceEdit", Resource: y})
	workspaceCall(t, s, request{Action: "switchWorkspace", Destination: first})
	v = repoState(t, s)
	if v.Items[1].Permission != "read" || v.Items[1].ID == y.ID {
		t.Fatal(v)
	}
}

func TestResourceDynamicReview(t *testing.T) {
	s, _ := workspaceFixture(t)
	ctx := t.Context()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "demo"), []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("demo", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	s.pickedFolder, s.folderToken = dir, "trusted"
	v := repoChange(t, s, request{Action: "resourceAdd", Token: "trusted"})
	x := v.Items[1]
	x.Discoverable = true
	for _, bad := range []string{"link", "../demo", ".git/config", "keys.pem", "/etc/passwd", ".env", "a/../../x"} {
		if _, err := localResourceFile(x, bad); err == nil {
			t.Fatal(bad)
		}
	}
	p := resourceOp{Tool: "local_read_file", Path: "demo", Reason: "check", ID: x.ID}
	if v.allowed(p, "codex") {
		t.Fatal("undisclosed resource")
	}
	v = repoChange(t, s, request{Action: "resourceEdit", Resource: x})
	if !v.allowed(p, "codex") {
		t.Fatal("missing reviewed request")
	}
	r := reviewedRepo(t, s, p)
	bad := r
	bad.Token = "wrong"
	if _, err := s.handle(ctx, bad); err == nil {
		t.Fatal("wrong review token")
	}
	r = reviewedRepo(t, s, p)
	if out := workspaceCall(t, s, r).(resourceResult).Output; out != "safe" || len(repoState(t, s).Selected) != 0 {
		t.Fatal(out)
	}
	if _, err := s.handle(ctx, r); err == nil {
		t.Fatal("replay")
	}
	r = reviewedRepo(t, s, p)
	r.Mode = "deny"
	workspaceCall(t, s, r)
	c, err := s.conversation(ctx, "main", 0)
	if err != nil || c.PendingResource != nil || len(c.Turns) != 3 || !strings.HasPrefix(c.latest().ResourceOutcome, "Denied") || !strings.HasPrefix(c.Turns[0].ResourceOutcome, "Not run") || !strings.HasPrefix(c.Turns[1].ResourceOutcome, "Completed") {
		t.Fatal("review history", c, err)
	}
	r = reviewedRepo(t, s, p)
	v = repoChange(t, s, request{Action: "resourcePolicy", Mode: "fixed"})
	if _, err := s.handle(ctx, r); err == nil || v.allowed(p, "codex") {
		t.Fatal("revocation failed")
	}
	v = repoChange(t, s, request{Action: "resourcePolicy", Mode: "auto"})
	p.Tool = "resource_attach"
	p.Path = ""
	r = repoProposal(t, s, p)
	s.autoResource(ctx, "main", v.Epoch, "codex", resourceAnswer(p), r.ID)
	if repoState(t, s).Selected[x.ID] != "thread" {
		t.Fatal("automatic attach failed")
	}
	p.Tool = "resource_release"
	r = reviewedRepo(t, s, p)
	workspaceCall(t, s, r)
	if len(repoState(t, s).Selected) != 0 {
		t.Fatal("release failed")
	}
	inline := strings.ReplaceAll(resourceAnswer(p), "\n", " ")
	if got := parseResource(inline); got == nil || *got != p {
		t.Fatal("inline fence", got)
	}
	for _, invalid := range []string{strings.TrimSuffix(inline, "```"), inline + inline, "before\n" + resourceAnswer(p), resourceAnswer(p) + " extra", strings.Replace(resourceAnswer(p), "\"tool\"", "\"other\"", 1)} {
		if parseResource(invalid) != nil {
			t.Fatal(invalid)
		}
	}
}

func githubReply(raw string) *http.Response {
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(raw))}
}

func TestGitHubAnonymousCheck(t *testing.T) {
	s, _ := workspaceFixture(t)
	v := repoChange(t, s, request{Action: "resourceAdd", Repositories: []string{"Team/web"}})
	x := v.Items[1]
	if x.Health != "Anonymous" {
		t.Fatal(x.Health)
	}
	name := "Team/Web"
	s.githubTransport = oauthTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.String() != "https://api.github.com/repos/team/web" || r.Header.Get("Authorization") != "" {
			t.Fatal("unexpected metadata request")
		}
		return githubReply(`{"full_name":"` + name + `","default_branch":"main"}`), nil
	})
	r := request{Scope: s.spaceID(), Thread: "main", Action: "resourceInspect", ResourceEpoch: v.Epoch, Resource: resource{ID: x.ID}}
	if out := workspaceCall(t, s, r).(string); !strings.Contains(out, "Team/Web") {
		t.Fatal(out)
	}
	name = "other/web"
	if _, err := s.handle(t.Context(), r); err == nil {
		t.Fatal("verified a different repository")
	}
	if after := repoState(t, s); after.Epoch != v.Epoch || len(after.Selected) != 0 {
		t.Fatal("checking a repository changed thread access")
	}
}

func TestGitHubMetadataNotFound(t *testing.T) {
	s, _ := workspaceFixture(t)
	s.envVault = fakeVault{}
	s.githubTransport = oauthTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/user" {
			return githubReply(`{"login":"test"}`), nil
		}
		resp := githubReply(`{"message":"not found"}`)
		resp.StatusCode = http.StatusNotFound
		return resp, nil
	})
	a := workspaceCall(t, s, request{Thread: "main", Action: "githubConnect", Token: "test-only-credential"}).(githubAccount)
	for _, tc := range []struct{ account, tool, hint string }{
		{"", "github_repository", "anonymous check"},
		{a.ID, "github_repository", "saved account"},
		{"", "github_read_file", "branch"},
	} {
		_, err := s.githubOperation(t.Context(), resource{Name: "team/web", Account: tc.account}, resourceOp{Tool: tc.tool, Path: "README.md"})
		if err == nil || !strings.Contains(err.Error(), "HTTP 404") || !strings.Contains(err.Error(), tc.hint) {
			t.Fatalf("%s: expected %q in %v", tc.tool, tc.hint, err)
		}
	}
}

func TestGitHubReviewedOperations(t *testing.T) {
	s, _ := workspaceFixture(t)
	s.envVault = fakeVault{}
	const secret = "test-only-credential"
	requests := 0
	s.githubTransport = oauthTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.Host != "api.github.com" || r.Header.Get("Authorization") != "Bearer "+secret {
			t.Fatal("unexpected destination")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /user":
			return githubReply(`{"login":"test"}`), nil
		case "GET /user/repos":
			return githubReply(`[{"full_name":"team/web"}]`), nil
		case "GET /repos/team/web/contents/docs/hello world.md":
			if r.URL.Query().Get("ref") != "release/v1" {
				t.Fatal(r.URL)
			}
			return githubReply(`{"type":"file","encoding":"base64","content":"b2s="}`), nil
		case "GET /search/code":
			if r.URL.Query().Get("q") != "main repo:team/web" {
				t.Fatal(r.URL)
			}
			return githubReply(`{"items":[{"path":"main.go"}]}`), nil
		case "GET /repos/team/web/issues":
			return githubReply(`[{"title":"issue"},{"title":"not an issue","pull_request":{}}]`), nil
		case "GET /repos/team/web/pulls":
			return githubReply(`[{"number":3,"title":"Open PR","body":"only on detail"}]`), nil
		case "GET /repos/team/web/pulls/3":
			return githubReply(`{"head":{"sha":"0123456789012345678901234567890123456789"}}`), nil
		case "GET /repos/team/web/commits/0123456789012345678901234567890123456789/check-runs":
			return githubReply(`{"check_runs":[{"name":"build"}]}`), nil
		case "POST /repos/team/web/issues":
			var args map[string]string
			if json.NewDecoder(r.Body).Decode(&args) != nil || args["title"] != "A" || args["body"] != "B" {
				t.Fatal(args)
			}
			return githubReply(`{"number":2}`), nil
		case "POST /repos/team/web/pulls":
			var args map[string]any
			if json.NewDecoder(r.Body).Decode(&args) != nil || args["head"] != "topic" || args["base"] != "main" || args["draft"] != true {
				t.Fatal("expected draft PR on reviewed branches", args)
			}
			return githubReply(`{"number":4}`), nil
		case "POST /repos/team/web/issues/4/comments":
			return githubReply(`{"body":"done"}`), nil
		default:
			t.Fatal(r.Method, r.URL)
			return nil, nil
		}
	})
	a := workspaceCall(t, s, request{Thread: "main", Action: "githubConnect", Token: secret}).(githubAccount)
	if names := workspaceCall(t, s, request{Thread: "main", Action: "githubDiscover", ID: 1, Resource: resource{Account: a.ID}}).([]string); len(names) != 1 {
		t.Fatal(names)
	}
	v := repoChange(t, s, request{Action: "resourceAdd", Resource: resource{Account: a.ID}, Repositories: []string{"team/web"}})
	x := v.Items[1]
	x.Branch = "release/v1"
	repoChange(t, s, request{Action: "resourceEdit", Resource: x})
	v = repoChange(t, s, request{Action: "resourceSelect", Mode: "thread", Resource: x})
	raw, _ := json.Marshal(v)
	if strings.Contains(string(raw), secret) || strings.Contains(v.instruction("claude"), a.ID) {
		t.Fatal("credential exposure")
	}
	p := resourceOp{Tool: "github_read_file", ID: x.ID, Path: "docs/hello world.md", Reason: "inspect"}
	r := reviewedRepo(t, s, p)
	if requests != 2 {
		t.Fatal("review performed call")
	}
	if out := workspaceCall(t, s, r).(resourceResult).Output; out != "ok" {
		t.Fatal(out)
	}
	p.Tool = "github_search_code"
	p.Query = "main repo:outside/other"
	if v.allowed(p, "codex") {
		t.Fatal("query injection")
	}
	p.Query = "main"
	workspaceCall(t, s, reviewedRepo(t, s, p))
	p.Tool = "github_list_issues"
	if out := workspaceCall(t, s, reviewedRepo(t, s, p)).(resourceResult).Output; strings.Contains(out, "not an issue") {
		t.Fatal(out)
	}
	p.Tool = "github_checks"
	p.Number = 3
	if out := workspaceCall(t, s, reviewedRepo(t, s, p)).(resourceResult).Output; !strings.Contains(out, "build") {
		t.Fatal(out)
	}
	p = resourceOp{Tool: "github_list_prs", ID: x.ID, Reason: "review"}
	if out := workspaceCall(t, s, reviewedRepo(t, s, p)).(resourceResult).Output; !strings.Contains(out, "Open PR") || strings.Contains(out, "only on detail") {
		t.Fatal(out)
	}
	p = resourceOp{Tool: "github_create_issue", ID: x.ID, Title: "A", Body: "B", Reason: "report"}
	if v.allowed(p, "cursor") {
		t.Fatal("read grant permitted write")
	}
	x.Permission = "propose"
	repoChange(t, s, request{Action: "resourceEdit", Resource: x})
	r = reviewedRepo(t, s, p)
	if _, err := s.handle(t.Context(), r); err == nil {
		t.Fatal("proposal executed")
	}
	x.Permission = "write"
	repoChange(t, s, request{Action: "resourceEdit", Resource: x})
	r = reviewedRepo(t, s, p)
	workspaceCall(t, s, r)
	if _, err := s.handle(t.Context(), r); err == nil {
		t.Fatal("duplicate write")
	}
	for _, op := range []resourceOp{
		{Tool: "github_create_pr", ID: x.ID, Title: "Draft", Head: "topic", Base: "main", Reason: "review"},
		{Tool: "github_comment", ID: x.ID, Number: 4, Body: "done", Reason: "reply"},
	} {
		before := requests
		r = reviewedRepo(t, s, op)
		if requests != before {
			t.Fatal("network request before approval")
		}
		workspaceCall(t, s, r)
		if requests != before+1 {
			t.Fatal("expected exactly one write")
		}
	}
	r = reviewedRepo(t, s, p)
	workspaceCall(t, s, request{Action: "githubDisconnect", Thread: "main", Resource: x})
	if _, err := s.handle(t.Context(), r); err == nil || len(s.envVault.(fakeVault)) != 0 {
		t.Fatal("disconnected account usable")
	}
}

func TestGitHubDevice(t *testing.T) {
	s, _ := workspaceFixture(t)
	s.envVault = fakeVault{}
	t.Setenv("GHOSTPLEX_GITHUB_CLIENT_ID", "fixture")
	s.githubTransport = oauthTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/login/device/code":
			return githubReply(`{"device_code":"private","user_code":"CODE","verification_uri":"https://github.com/login/device","expires_in":100}`), nil
		case "/login/oauth/access_token":
			return githubReply(`{"access_token":"test-private-value"}`), nil
		case "/user":
			return githubReply(`{"login":"example"}`), nil
		default:
			t.Fatal(r.URL)
			return nil, nil
		}
	})
	if out := workspaceCall(t, s, request{Action: "githubDevice", Thread: "main"}); out != "CODE" {
		t.Fatal("device response")
	}
	s.device.next = time.Now()
	a := workspaceCall(t, s, request{Action: "githubPoll", Thread: "main"}).(githubAccount)
	if a.Login != "example" || s.device != nil {
		t.Fatal(a)
	}
}

func TestGitResourceWorktree(t *testing.T) {
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		t.Skip("git required")
	}
	s, _ := workspaceFixture(t)
	ctx := t.Context()
	dir := t.TempDir()
	run := func(folder string, args ...string) string {
		t.Helper()
		out, err := gitCommand(ctx, folder, "", args...)
		if err != nil {
			t.Fatal(args, err)
		}
		return strings.TrimSpace(out)
	}
	run(dir, "init", "--initial-branch=main")
	write := func(folder, value string) {
		if err := os.WriteFile(filepath.Join(folder, "file.txt"), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		run(folder, "add", "--", "file.txt")
	}
	write(dir, "original")
	run(dir, "-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "-m", "initial")
	original := run(dir, "rev-parse", "HEAD")
	s.pickedFolder, s.folderToken = dir, "pick"
	v := repoChange(t, s, request{Action: "resourceAdd", Token: "pick"})
	x := v.Items[1]
	x.Permission = "write"
	repoChange(t, s, request{Action: "resourceEdit", Resource: x})
	v = repoChange(t, s, request{Action: "resourceCheckout", Resource: resource{ID: x.ID, Agent: "codex", Task: "task"}})
	child := v.Items[2]
	if child.Kind != "worktree" || child.Permission != "read" {
		t.Fatal(child)
	}
	child.Permission = "write"
	repoChange(t, s, request{Action: "resourceEdit", Resource: child})
	v = repoChange(t, s, request{Action: "resourceSelect", Mode: "thread", Resource: child})
	if v.instruction("cursor") != "" || !strings.Contains(v.instruction("codex"), child.Branch) {
		t.Fatal("worktree scope")
	}
	write(child.Folder, "new")
	p := resourceOp{Tool: "git_commit", Title: "change", ID: child.ID, Reason: "review"}
	r := reviewedRepo(t, s, p)
	write(child.Folder, "different")
	if _, err := s.handle(ctx, r); err == nil {
		t.Fatal("stale review")
	}
	r = reviewedRepo(t, s, p)
	workspaceCall(t, s, r)
	if run(dir, "rev-parse", "HEAD") != original || run(child.Folder, "show", "HEAD:file.txt") != "different" {
		t.Fatal("checkout was not isolated")
	}
	for _, tool := range []string{"git_status", "git_diff", "git_branch", "git_log"} {
		p.Tool = tool
		result := workspaceCall(t, s, reviewedRepo(t, s, p)).(resourceResult)
		if tool == "git_log" && !strings.HasPrefix(result.Output, run(child.Folder, "show", "-s", "--format=%H %cI %s", "HEAD")) {
			t.Fatal("missing local HEAD or commit time", result.Output)
		}
	}
	p = resourceOp{Tool: "git_stage_file", ID: child.ID, Reason: "test", Path: "new.txt", Body: "new text"}
	workspaceCall(t, s, reviewedRepo(t, s, p))
	if run(child.Folder, "show", ":new.txt") != p.Body {
		t.Fatal("new file not staged")
	}
	p.Path, p.Body = "file.txt", "replacement"
	r = reviewedRepo(t, s, p)
	if _, err := worktreeFile(ctx, child, p, "stale"); err == nil {
		t.Fatal("replaced unreviewed content")
	}
	workspaceCall(t, s, r)
	if run(child.Folder, "show", ":file.txt") != p.Body || run(dir, "show", ":file.txt") != "original" {
		t.Fatal("expected staged replacement only in the isolated checkout")
	}
	result := workspaceCall(t, s, request{Action: "resourceInspect", Thread: "main", Resource: child, ResourceEpoch: v.Epoch}).(string)
	if !strings.Contains(result, "+new text") || !strings.Contains(result, "+replacement") || !strings.Contains(result, "-original") {
		t.Fatal(result)
	}
	if _, err := s.handle(ctx, repoProposal(t, s, p)); err == nil {
		t.Fatal("overwrote a dirty file")
	}
	run(dir, "config", "filter.unsafe.clean", "false")
	if checkGit(ctx, x) == nil {
		t.Fatal("custom git config allowed")
	}
}
