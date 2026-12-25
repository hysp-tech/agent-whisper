package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hysp-tech/ghostplex/internal/project"
)

// This flow is local to the human-facing bridge, not an agent operation. A
// list of accessible private repositories must never become chat context.
type githubPlan struct {
	Token, Login, Name, Visibility, Default, Permission, Previous, Branch string
	Linked, Selected, LocalSelected                                       bool
	Folder, LocalBranch, LocalPermission, Warning                         string
	workspace, thread, epoch                                              string
	who                                                                   ghIdentity
	local                                                                 resource
	expires                                                               time.Time
}
type githubPage struct {
	Login string
	Names []string
	More  bool
}

func (s *session) checkGH(ctx context.Context, r request, v *resourceView) (any, error) {
	s.githubPlan = nil
	name := ""
	if r.Resource.Name != "" {
		var err error
		name, err = normalizeRepo(r.Resource.Name)
		if err != nil {
			return nil, err
		}
	} else if r.ID < 1 || r.ID > 1000 {
		return nil, errResources
	}
	who, err := s.cliUser(ctx)
	if err != nil {
		return nil, err
	}
	a := githubAccess{s: s, cli: who}
	if name == "" {
		var rows []githubRow
		if err = a.readAfterLogin(ctx, fmt.Sprintf("/user/repos?sort=updated&per_page=50&page=%d", r.ID), &rows); err != nil {
			return nil, err
		}
		page := githubPage{Login: who.Login, More: len(rows) == 50}
		for _, row := range rows {
			if _, e := normalizeRepo(row.FullName); e == nil {
				page.Names = append(page.Names, row.FullName)
			}
		}
		return page, nil
	}
	var row githubRow
	if err = a.readAfterLogin(ctx, "/repos/"+name, &row); err != nil {
		if errors.Is(err, githubHTTPError(404)) {
			return nil, fmt.Errorf("GitHub returned HTTP 404 for @%s. Check the repository name and this account’s access.", who.Login)
		}
		return nil, err
	}
	if !strings.EqualFold(row.FullName, name) {
		return nil, errors.New("GitHub returned a different repository. Check its current owner and name.")
	}
	p := githubPlan{Token: rand.Text(), Login: who.Login, Name: row.FullName, Default: row.Default, Visibility: row.Visibility, Permission: "read", workspace: s.spaceID(), thread: r.Thread, epoch: v.Epoch, who: who, expires: time.Now().Add(5 * time.Minute)}
	for _, x := range v.Items {
		if x.Kind == "github" && x.Name == name {
			p.Permission, p.Previous, p.Branch = x.Permission, x.Health, x.Branch
			p.Selected = v.Selected[x.ID] != ""
			if x.CheckoutID != "" {
				p.Linked = true
				if local := v.lookup(x.CheckoutID); local != nil {
					p.local = *local
				}
			}
			break
		}
	}
	if !p.Linked {
		p.local = s.findCheckout(ctx, v, row.FullName)
	}
	if p.local.Folder != "" {
		p.Folder, p.LocalPermission = p.local.Folder, p.local.Permission
		p.LocalSelected = v.Selected[p.local.ID] != ""
		if verifyOrigin(ctx, p.local, name) != nil {
			p.Warning = "Linked checkout could not be verified. Check the folder and origin under Manage resources."
		} else if branch, e := gitCommand(ctx, p.Folder, "", "branch", "--show-current"); e == nil {
			p.LocalBranch = strings.TrimSpace(branch)
		}
	} else if p.Linked {
		p.Warning = "The linked checkout is missing. Check Manage resources."
	}
	s.githubPlan = &p
	return p, nil
}

// Inspect only known roots and exact-name candidates, never walk the disk.
// Unregistered paths can only enter via this native, origin-verified plan.
func (s *session) findCheckout(ctx context.Context, v *resourceView, fullName string) resource {
	name := strings.ToLower(fullName)
	for _, x := range v.Items {
		if x.Kind == "git" && !slices.ContainsFunc(v.Items, func(y resource) bool { return y.CheckoutID == x.ID }) && verifyOrigin(ctx, x, name) == nil {
			return x
		}
	}
	storage, err := project.WorkspaceHome()
	if err != nil {
		return resource{}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return resource{}
	}
	_, leaf, _ := strings.Cut(fullName, "/")
	var paths []string
	for _, base := range []string{filepath.Dir(s.project.Root), filepath.Join(home, "workspace")} {
		if base != "/" && !inside(storage, base) {
			paths = append(paths, filepath.Join(base, leaf), filepath.Join(base, strings.ToLower(leaf)))
		}
	}
	if spaces, e := s.workspaces(ctx); e == nil {
		for _, w := range spaces {
			if w.Folder != "" && !w.Archived {
				paths = append(paths, w.Folder)
			}
		}
	}
	seen := map[string]bool{}
	for _, dir := range paths {
		if seen[dir] || !filepath.IsAbs(dir) || inside(storage, dir) || inside(dir, storage) {
			continue
		}
		seen[dir] = true
		if real, e := filepath.EvalSymlinks(dir); e != nil || real != dir {
			continue
		}
		if info, e := os.Lstat(filepath.Join(dir, ".git")); e != nil || !info.IsDir() {
			continue
		}
		if slices.ContainsFunc(v.Items, func(x resource) bool { return x.Folder == dir }) {
			continue
		}
		x := folderResource(dir)
		if verifyOrigin(ctx, x, name) == nil {
			return x
		}
	}
	return resource{}
}

func (s *session) applyGH(ctx context.Context, r request, v *resourceView) (any, error) {
	p := s.githubPlan
	s.githubPlan = nil
	if p == nil || r.Token != p.Token || p.workspace != s.spaceID() || p.thread != r.Thread || p.epoch != v.Epoch || time.Now().After(p.expires) {
		return nil, errors.New("This GitHub review expired or is no longer current.")
	}
	if err := (githubAccess{s: s, cli: p.who}).verify(ctx); err != nil {
		return nil, err
	}
	name := strings.ToLower(p.Name)
	var repo *resource
	for i, x := range v.Items {
		if x.Kind == "github" && x.Name == name {
			repo = &v.Items[i]
			break
		}
	}
	if repo == nil {
		v.Items = append(v.Items, resource{ID: rand.Text(), Kind: "github", Name: name, Permission: "read"})
		repo = &v.Items[len(v.Items)-1]
	}
	for _, tree := range v.Items {
		if tree.Kind == "worktree" && tree.Parent == repo.ID {
			lease, e := s.lockTree(tree)
			if e != nil {
				return nil, e
			}
			defer lease.Close()
		}
	}
	prefix := cliPrefix(p.who.ID)
	id := ""
	for _, a := range v.Accounts {
		if strings.HasPrefix(a.ID, prefix) && a.Login == p.Login {
			id = a.ID
			break
		}
	}
	create := id == ""
	if create {
		id = prefix + rand.Text()
	}
	if repo.Account != id {
		repo.Account = id
		repo.GrantVersion = rand.Text()
		delete(v.AutoReads, repo.ID)
	}
	if v.Selected[repo.ID] == "" {
		v.Selected[repo.ID] = "thread"
	}
	if r.Enabled {
		if p.Folder == "" || p.Warning != "" || verifyOrigin(ctx, p.local, name) != nil {
			return nil, errors.New("Checkout changed. Check the repository again.")
		}
		repo.CheckoutID = p.local.ID
		if v.lookup(p.local.ID) == nil {
			v.Items = append(v.Items, p.local)
		}
		if v.Selected[p.local.ID] == "" {
			v.Selected[p.local.ID] = "thread"
		}
	}
	if len(v.Selected) > 16 || len(v.Items) > 100 {
		return nil, errors.New("Limit each workspace to 100 resources and each thread to 16 selections.")
	}
	if create {
		if _, err := s.registry.ExecContext(ctx, "INSERT INTO github_accounts VALUES(?,?)", id, p.Login); err != nil {
			return nil, err
		}
	}
	if err := s.saveBook(ctx, v.resourceBook); err != nil {
		if create {
			s.registry.ExecContext(ctx, "DELETE FROM github_accounts WHERE id=?", id)
		}
		return nil, err
	}
	if err := s.saveSelection(ctx, r.Thread, v); err != nil {
		return nil, errors.New("Workspace connection saved, but the thread selection could not be updated. Review Repos.")
	}
	return s.resourceView(ctx, r.Thread)
}
