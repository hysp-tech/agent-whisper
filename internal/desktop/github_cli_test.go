package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeGH(t *testing.T, s *session) *ghIdentity {
	t.Helper()
	who := ghIdentity{Login: "designer", ID: 123}
	s.envVault = fakeVault{}
	s.ghAPI = func(_ context.Context, endpoint string, body, out any) error {
		if body != nil {
			t.Fatal("unexpected write")
		}
		switch endpoint {
		case "/user":
			*out.(*ghIdentity) = who
			return nil
		case "/user/repos?sort=updated&per_page=50&page=1":
			return json.Unmarshal([]byte(`[{"full_name":"Team/Web"},{"full_name":"../bad"}]`), out)
		case "/repos/team/web":
			return json.Unmarshal([]byte(`{"full_name":"Team/Web","default_branch":"master","visibility":"private"}`), out)
		case "/repos/team/web/contents/README.md":
			return json.Unmarshal([]byte(`{"type":"file","encoding":"base64","content":"b2s="}`), out)
		default:
			t.Fatalf("unexpected GitHub endpoint %s", endpoint)
			return nil
		}
	}
	return &who
}
func ghReview(t *testing.T, s *session) (githubPlan, request) {
	t.Helper()
	r := request{Scope: s.spaceID(), Thread: "main", ResourceEpoch: repoState(t, s).Epoch, Action: "resourceGHCheck", Resource: resource{Name: "https://github.com/team/Web"}}
	p := workspaceCall(t, s, r).(githubPlan)
	return p, request{Action: "resourceGHApply", Thread: r.Thread, Scope: r.Scope, ResourceEpoch: r.ResourceEpoch, Token: p.Token}
}
func TestGitHubCLIReview(t *testing.T) {
	s, _ := workspaceFixture(t)
	who := fakeGH(t, s)
	page := workspaceCall(t, s, request{Thread: "main", Action: "resourceGHCheck", ID: 1}).(githubPage)
	if page.Login != "designer" || len(page.Names) != 1 || page.Names[0] != "Team/Web" {
		t.Fatal(page)
	}
	p, r := ghReview(t, s)
	if p.Visibility != "private" || p.Default != "master" || p.Login != "designer" || p.Folder != "" {
		t.Fatal(p)
	}
	if v := repoState(t, s); len(v.Items) != 1 || len(v.Accounts) != 0 || len(v.Selected) != 0 {
		t.Fatal("check changed access")
	}
	r.Resource = resource{Name: "other/repo", Permission: "write", Folder: "/tmp"}
	v := workspaceCall(t, s, r).(*resourceView)
	x := v.Items[1]
	if x.Name != "team/web" || x.Permission != "read" || !strings.HasPrefix(x.Account, "gh:123:") || v.Selected[x.ID] != "thread" || len(v.AutoReads) != 0 || len(s.envVault.(fakeVault)) != 0 {
		t.Fatal(x)
	}
	if _, err := s.handle(t.Context(), r); err == nil {
		t.Fatal("reused a proposal")
	}
	if out, err := s.githubOperation(t.Context(), x, resourceOp{Tool: "github_read_file", Path: "README.md"}); err != nil || out != "ok" {
		t.Fatal(out, err)
	}
	if strings.Contains(v.instruction("codex"), "designer") || strings.Contains(v.instruction("codex"), x.Account) {
		t.Fatal("identity leaked to model")
	}
	who.ID++
	if _, err := s.inspectResource(t.Context(), x); !errors.Is(err, errGHChanged) {
		t.Fatal(err)
	}
	who.ID--
	workspaceCall(t, s, request{Action: "githubDisconnect", Thread: "main", Resource: x})
	if _, err := s.inspectResource(t.Context(), x); err == nil {
		t.Fatal("disconnected account reused")
	}
	_, r = ghReview(t, s)
	v = workspaceCall(t, s, r).(*resourceView)
	if v.Items[1].Account == x.Account || len(v.Items) != 2 {
		t.Fatal("reused disconnected handle or added duplicate")
	}
}
func TestGitHubCLIStalePlan(t *testing.T) {
	s, _ := workspaceFixture(t)
	who := fakeGH(t, s)
	_, r := ghReview(t, s)
	who.ID++
	if _, err := s.handle(t.Context(), r); !errors.Is(err, errGHChanged) {
		t.Fatal(err)
	}
	_, r = ghReview(t, s)
	r.Thread = "other"
	if _, err := s.handle(t.Context(), r); err == nil {
		t.Fatal("cross-thread approval")
	}
	_, r = ghReview(t, s)
	s.githubPlan.expires = time.Now().Add(-time.Second)
	if _, err := s.handle(t.Context(), r); err == nil {
		t.Fatal("expired approval")
	}
	_, r = ghReview(t, s)
	r.Enabled = true
	if _, err := s.handle(t.Context(), r); err == nil {
		t.Fatal("attached missing local checkout")
	}
	_, r = ghReview(t, s)
	repoChange(t, s, request{Action: "resourcePolicy", Mode: "fixed"})
	if _, err := s.handle(t.Context(), r); err == nil {
		t.Fatal("stale scope")
	}
	if v := repoState(t, s); len(v.Accounts) != 0 || len(v.Items) != 1 || len(v.Selected) != 0 {
		t.Fatal("stale approval changed configuration")
	}
}
func TestGitHubCLIExistingRepository(t *testing.T) {
	s, _ := workspaceFixture(t)
	fakeGH(t, s)
	v := repoChange(t, s, request{Action: "resourceAdd", Repositories: []string{"team/web"}})
	x := v.Items[1]
	x.Permission = "write"
	x.Branch = "stable"
	x.Role = "API"
	repoChange(t, s, request{Action: "resourceEdit", Resource: x})
	repoChange(t, s, request{Action: "resourceSelect", Resource: x, Mode: "pin"})
	repoChange(t, s, request{Action: "resourceAutoReads", Client: "codex", Resource: x, Enabled: true})
	p, r := ghReview(t, s)
	if !p.Selected || p.Permission != "write" || p.Branch != "stable" || p.Previous != "Anonymous" {
		t.Fatal(p)
	}
	v = workspaceCall(t, s, r).(*resourceView)
	if len(v.Items) != 2 || v.Items[1].Role != "API" || v.Items[1].Branch != "stable" || v.Items[1].Permission != "write" || v.Selected[x.ID] != "pin" || len(v.AutoReads) != 0 {
		t.Fatal(v)
	}
}
func TestGitHubCLILocalCheckout(t *testing.T) {
	s, _ := workspaceFixture(t)
	fakeGH(t, s)
	home, err := filepath.EvalSymlinks(os.Getenv("HOME"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	dir := filepath.Join(home, "workspace", "Web")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		if _, e := gitCommand(t.Context(), dir, "", args...); e != nil {
			t.Fatal(e)
		}
	}
	git("init", "--initial-branch=master")
	git("remote", "add", "origin", "git@github.com:Team/Web.git")
	p, r := ghReview(t, s)
	if p.Folder != dir || p.Linked {
		t.Fatal(p)
	}
	v := workspaceCall(t, s, r).(*resourceView)
	if len(v.Items) != 2 || v.Items[1].CheckoutID != "" {
		t.Fatal("implicit mapping")
	}
	_, r = ghReview(t, s)
	r.Enabled = true
	git("remote", "set-url", "origin", "git@github.com:other/repo.git")
	if _, err := s.handle(t.Context(), r); err == nil {
		t.Fatal("approved changed origin")
	}
	git("remote", "set-url", "origin", "git@github.com:Team/Web.git")
	_, r = ghReview(t, s)
	r.Enabled = true
	v = workspaceCall(t, s, r).(*resourceView)
	if len(v.Items) != 3 || v.Items[1].CheckoutID != v.Items[2].ID || v.Items[2].Folder != dir || len(v.Selected) != 2 || len(v.AutoReads) > 0 {
		t.Fatal(v)
	}
	p, _ = ghReview(t, s)
	if !p.Linked || !p.LocalSelected {
		t.Fatal(p)
	}
}

type lockedGitHubVault struct{ fakeVault }

func (lockedGitHubVault) get(string) (string, error) { return "", keychainStatus(-25308) }

func TestGitHubCLIReplacesUnavailableKeychainRoute(t *testing.T) {
	s, _ := workspaceFixture(t)
	fakeGH(t, s)
	s.envVault = lockedGitHubVault{fakeVault{}}
	if _, err := s.registry.ExecContext(t.Context(), `INSERT INTO github_accounts VALUES('legacy','designer')`); err != nil {
		t.Fatal(err)
	}
	v := repoChange(t, s, request{Action: "resourceAdd", Repositories: []string{"Team/Web"}, Resource: resource{Account: "legacy"}})
	x := v.Items[1]
	if _, err := s.inspectResource(t.Context(), x); err == nil || !strings.Contains(err.Error(), "Keychain interaction not allowed") {
		t.Fatalf("missing reason for unavailable account: %v", err)
	}
	p, r := ghReview(t, s)
	if p.Previous != "@designer" || repoState(t, s).Items[1].Account != "legacy" {
		t.Fatal("review must preserve old credentials until approval")
	}
	v = workspaceCall(t, s, r).(*resourceView)
	if len(v.Accounts) != 2 || v.Items[1].ID != x.ID || v.Items[1].Health != "@designer · GitHub CLI" {
		t.Fatal("expected a separate CLI handle on the same repository")
	}
	if _, err := s.inspectResource(t.Context(), v.Items[1]); err != nil {
		t.Fatal(err)
	}
}

func TestGitHubCLIAccountChangesDuringRead(t *testing.T) {
	s, _ := workspaceFixture(t)
	who := fakeGH(t, s)
	original := s.ghAPI
	s.ghAPI = func(ctx context.Context, endpoint string, body, out any) error {
		err := original(ctx, endpoint, body, out)
		if endpoint != "/user" {
			who.ID++
		}
		return err
	}
	r := request{Scope: s.spaceID(), Thread: "main", Action: "resourceGHCheck", ID: 1}
	if value, err := s.handle(t.Context(), r); !errors.Is(err, errGHChanged) || value != nil || s.githubPlan != nil {
		t.Fatal("unexpected repository list after account switch")
	}
}
