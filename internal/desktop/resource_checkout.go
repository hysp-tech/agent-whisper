package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/hysp-tech/ghostplex/internal/project"
)

// Accept manual paths only via a native picker token. Never expose the
// registry, private conversations or assigned trees as ordinary folders.
func (s *session) pickedResourceFolder(token string) (string, error) {
	if token == "" || token != s.folderToken || s.pickedFolder == "" {
		return "", errResources
	}
	path, err := filepath.EvalSymlinks(s.pickedFolder)
	s.folderToken, s.pickedFolder = "", ""
	if err != nil || !filepath.IsAbs(path) {
		return "", errResources
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return "", errResources
	}
	home, err := project.WorkspaceHome()
	if err != nil || inside(path, home) || inside(home, path) {
		return "", errors.New("Choose a project outside GhostPlex storage and its parent folders.")
	}
	return path, nil
}

// Compare the literal local origin, not an expanded URL. Never display or
// persist remote strings (they may contain credentials).
func verifyOrigin(ctx context.Context, x resource, name string) error {
	if real, err := filepath.EvalSymlinks(x.Folder); err != nil || real != x.Folder {
		return errResources
	}
	if err := checkGit(ctx, x); err != nil {
		return err
	}
	bad := errors.New("Choose the checkout root with a single matching github.com origin (HTTPS or SSH, without credentials).")
	root, err := gitCommand(ctx, x.Folder, "", "rev-parse", "--show-toplevel")
	if err != nil || strings.TrimSuffix(root, "\n") != x.Folder {
		return bad
	}
	raw, err := gitCommand(ctx, x.Folder, "", "config", "--no-includes", "--get-all", "remote.origin.url")
	if err != nil {
		return bad
	}
	raw = strings.TrimSuffix(strings.ToLower(strings.TrimSuffix(raw, "\n")), "/")
	for _, prefix := range []string{"https://github.com/", "git@github.com:", "ssh://git@github.com/"} {
		if raw == prefix+name || raw == prefix+name+".git" {
			return nil
		}
	}
	return bad
}

// The checkout has its own ID so a remote selection never implies permission
// to read local files. Reuse an existing membership rather than duplicating it.
func (s *session) mapCheckout(ctx context.Context, b *resourceBook, repo *resource, r request) error {
	var local resource
	if r.Action == "resourceMap" && r.Resource.CheckoutID != "" {
		// An unlinked managed clone is still a workspace member. Reuse it
		// by ID and recheck its origin, without opening storage to the picker.
		x := b.lookup(r.Resource.CheckoutID)
		if x == nil || x.Kind != "git" || !x.Managed || r.Token != "" {
			return errResources
		}
		local = *x
	} else if r.Action == "resourceMap" {
		path, err := s.pickedResourceFolder(r.Token)
		if err != nil {
			return err
		}
		local = folderResource(path)
		for _, x := range b.Items {
			if x.Folder == path {
				local = x
				break
			}
		}
		if local.Kind != "git" {
			return errors.New("Choose a Git checkout, not a plain folder or assigned worktree.")
		}
	} else {
		if len(b.Items) >= 100 {
			return errResources
		}
		home, err := project.WorkspaceHome()
		if err != nil {
			return err
		}
		dir := filepath.Join(home, "checkouts", s.spaceID())
		if err = os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		access, err := s.githubAccess(ctx, repo.Account)
		if err != nil {
			return err
		}
		id := rand.Text()
		local = resource{ID: id, Folder: filepath.Join(dir, id+"-checkout"), Name: repo.Name + " · local", Kind: "git", Permission: "read", Managed: true}
		args := []string{"clone", "--no-tags", "--single-branch", "--template="}
		if repo.Branch != "" {
			args = append(args, "--branch", repo.Branch)
		}
		args = append(args, "--", "https://github.com/"+repo.Name+".git", local.Folder)
		if _, err = access.git(ctx, dir, args...); err != nil {
			return err
		}
	}
	for _, x := range b.Items {
		if x.CheckoutID == local.ID {
			return errors.New("Checkout already linked to a repository.")
		}
	}
	if err := verifyOrigin(ctx, local, repo.Name); err != nil {
		return err
	}
	repo.CheckoutID = local.ID
	if b.lookup(local.ID) == nil {
		b.Items = append(b.Items, local)
	}
	return nil
}

func (s *session) lockTree(x resource) (*os.File, error) {
	if x.Kind != "worktree" || filepath.Base(x.ID) != x.ID || x.ID == "" {
		return nil, errResources
	}
	f, err := claim(filepath.Join(s.project.Space, "worktree-"+x.ID+".lock"))
	if err != nil {
		return nil, errors.New("This worktree is busy. Finish its current run before changing it.")
	}
	return f, nil
}

func (s *session) checkTree(ctx context.Context, x resource) error {
	home, err := project.WorkspaceHome()
	if err != nil {
		return err
	}
	expected := filepath.Join(home, "checkouts", s.spaceID(), x.ID)
	real, err := filepath.EvalSymlinks(x.Folder)
	if err != nil || x.Kind != "worktree" || real != expected || real != x.Folder || !strings.HasPrefix(x.Branch, "ghostplex/") || !validBranch(x.Branch) || !gitSHA.MatchString(x.Start) {
		return errResources
	}
	info, err := os.Lstat(filepath.Join(real, ".git"))
	if err != nil || !info.Mode().IsRegular() {
		return errResources
	}
	if err = checkGit(ctx, x); err != nil {
		return err
	}
	ref, err := gitCommand(ctx, real, "", "symbolic-ref", "HEAD")
	if err != nil || strings.TrimSpace(ref) != "refs/heads/"+x.Branch {
		return errors.New("Switch back to the assigned worktree branch first.")
	}
	_, err = gitCommand(ctx, real, "", "merge-base", "--is-ancestor", x.Start, "HEAD")
	return err
}

// Verify against advertised branch tips, not stale local tracking refs. If a
// remote tip is newer than the local object database, fail closed for it.
func publishedBase(ctx context.Context, x resource, refs string) bool {
	if !gitSHA.MatchString(x.Start) {
		return false
	}
	var heads []string
	for _, ref := range strings.Split(refs, "\n") {
		sha, name, ok := strings.Cut(ref, "\t")
		if ok && gitSHA.MatchString(sha) && strings.HasPrefix(name, "refs/heads/") {
			if sha == x.Start {
				return true
			}
			heads = append(heads, sha)
		}
	}
	for _, head := range heads {
		if ctx.Err() != nil {
			return false
		}
		if _, err := gitCommand(ctx, x.Folder, "", "merge-base", "--is-ancestor", x.Start, head); err == nil {
			return true
		}
	}
	return false
}
