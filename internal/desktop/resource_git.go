package desktop

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/hysp-tech/ghostplex/internal/project"
	"github.com/hysp-tech/ghostplex/internal/sac"
)

func safeResourcePath(path string) bool {
	if len(path) > 512 || !filepath.IsLocal(path) || filepath.Clean(path) != path || strings.ContainsAny(path, "\\\x00\r\n") {
		return false
	}
	for _, part := range strings.Split(strings.ToLower(path), "/") {
		if strings.HasPrefix(part, ".") || part == "credentials" || part == "id_rsa" || part == "id_ed25519" || part == "id_ecdsa" || part == "id_dsa" || strings.HasPrefix(part, "credentials.") {
			return false
		}
		switch filepath.Ext(part) {
		case ".key", ".pem", ".p12", ".pfx", ".jks", ".sqlite", ".sqlite3", ".env":
			return false
		}
	}
	return true
}

func localResourceFile(x resource, path string) (string, error) {
	if !safeResourcePath(path) {
		return "", errResources
	}
	root, err := os.OpenRoot(x.Folder)
	if err != nil {
		return "", errors.New("Cannot open the selected folder.")
	}
	defer root.Close()
	current := ""
	for _, part := range strings.Split(path, "/") {
		current = filepath.Join(current, part)
		info, e := root.Lstat(current)
		if e != nil || info.Mode()&os.ModeSymlink != 0 || (current == path && !info.Mode().IsRegular()) {
			return "", errors.New("Select a regular, non-hidden file inside this resource. Symlinks are not supported.")
		}
	}
	f, err := root.Open(path)
	if err != nil {
		return "", errResources
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 24<<10+1))
	if err != nil {
		return "", errResources
	}
	return textResult(raw)
}

// Use only trusted checkouts. Disable global config, helpers and interactive
// prompts. A network invocation has a literal https://github.com URL and
// uses a scoped header or the signed-in gh helper, never a token in argv.
func gitCommand(ctx context.Context, dir, token string, args ...string) (string, error) {
	return gitWithAuth(ctx, dir, token, "", args...)
}

func gitWithAuth(ctx context.Context, dir, token, gh string, args ...string) (string, error) {
	options := []string{"--no-pager", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "credential.helper=", "-c", "http.followRedirects=false", "-c", "submodule.recurse=false", "-c", "gc.auto=0", "-c", "maintenance.auto=false", "-c", "protocol.allow=never", "-c", "protocol.https.allow=always"}
	var ghHome string
	if gh != "" {
		var err error
		ghHome, err = os.UserHomeDir()
		if err != nil {
			return "", errGHLogin
		}
		// Only the fixed gh helper gets the real HOME. Keep Git isolated from
		// user config and .netrc, and never interpolate a home path into shell code.
		options = append(options, "-c", `credential.https://github.com.helper=!HOME="$GHOSTPLEX_GH_HOME" `+gh+` auth git-credential`)
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/git", append(options, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/var/empty", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_CEILING_DIRECTORIES=" + filepath.Dir(dir), "LC_ALL=C"}
	if ghHome != "" {
		cmd.Env = append(cmd.Env, "GHOSTPLEX_GH_HOME="+ghHome, "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1")
	}
	if token != "" {
		cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.https://github.com/.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token)))
	}
	out := capture{limit: 24 << 10}
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", errors.New("Git failed. Check the checkout, Git installation, branch, staged changes or GitHub permissions.")
	}
	if out.truncated {
		return "", errors.New("Git output exceeds 24 KiB; narrow the changes before review.")
	}
	return textResult(out.buf.Bytes())
}

func checkGit(ctx context.Context, x resource) error {
	info, err := os.Lstat(filepath.Join(x.Folder, ".git"))
	if err != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
		return errors.New("Not a Git checkout.")
	}
	keys, err := gitCommand(ctx, x.Folder, "", "config", "--no-includes", "--show-scope", "--name-only", "--list")
	if err != nil {
		return err
	}
	// Include per-worktree configuration as well as the shared config.
	for _, line := range strings.Split(strings.TrimSpace(strings.ToLower(keys)), "\n") {
		scope, key, ok := strings.Cut(line, "\t")
		if !ok {
			return errResources
		}
		if scope == "command" {
			continue
		}
		switch key {
		case "extensions.worktreeconfig", "core.repositoryformatversion", "core.filemode", "core.bare", "core.logallrefupdates", "core.ignorecase", "core.precomposeunicode", "core.autocrlf", "user.name", "user.email", "remote.origin.tagopt":
			continue
		}
		if strings.HasPrefix(key, "remote.") && (strings.HasSuffix(key, ".url") || strings.HasSuffix(key, ".fetch")) ||
			strings.HasPrefix(key, "branch.") && (strings.HasSuffix(key, ".remote") || strings.HasSuffix(key, ".merge") || strings.HasSuffix(key, ".vscode-merge-base")) {
			continue
		}
		return errors.New("This checkout uses custom Git configuration. Use a clean clone for managed Git operations.")
	}
	return nil
}

var gitSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

func gitHead(ctx context.Context, x resource) (string, error) {
	sha, err := gitCommand(ctx, x.Folder, "", "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	sha = strings.TrimSpace(sha)
	if !gitSHA.MatchString(sha) {
		return "", errResources
	}
	return sha, nil
}

// A worktree is created only by an explicit human action, not by a handoff.
// Each gets a fresh, non-default branch and a new unselected membership.
func (s *session) checkout(ctx context.Context, x resource, r request) (resource, error) {
	var empty resource
	_, validAgent := chatHarnesses[r.Resource.Agent]
	if (x.Kind != "github" && x.Kind != "git") || !sac.ValidLabel(r.Resource.Task) || !validAgent {
		return empty, errors.New("Choose a harness and a short task ID.")
	}
	home, err := project.WorkspaceHome()
	if err != nil {
		return empty, err
	}
	dir := filepath.Join(home, "checkouts", s.spaceID())
	if err = os.MkdirAll(dir, 0700); err != nil {
		return empty, err
	}
	id := rand.Text()
	branch := "ghostplex/" + r.Resource.Agent + "/" + r.Resource.Task + "-" + id[:8]
	if !validBranch(branch) {
		return empty, errResources
	}
	folder := filepath.Join(dir, id)
	source := x
	if x.Kind == "github" && source.Folder == "" {
		access, err := s.githubAccess(ctx, x.Account)
		if err != nil {
			return empty, err
		}
		source.Folder = folder + "-source"
		args := []string{"clone", "--no-checkout", "--no-tags", "--single-branch", "--template="}
		if x.Branch != "" {
			args = append(args, "--branch", x.Branch)
		}
		args = append(args, "--", "https://github.com/"+x.Name+".git", source.Folder)
		if _, err = access.git(ctx, dir, args...); err != nil {
			return empty, err
		}
	}
	if err = checkGit(ctx, source); err != nil {
		return empty, err
	}
	start, err := gitHead(ctx, source)
	if err != nil {
		return empty, err
	}
	if _, err = gitCommand(ctx, source.Folder, "", "worktree", "add", "-b", branch, "--", folder, start); err != nil {
		return empty, err
	}
	return resource{ID: id, Name: x.Name + " · " + r.Resource.Task, Kind: "worktree", OwnerThread: r.Thread, Agent: r.Resource.Agent, Task: r.Resource.Task, Parent: x.ID, Folder: folder, Branch: branch, Start: start, Permission: "read"}, nil
}

func gitPreview(ctx context.Context, x resource, p resourceOp) (string, error) {
	if err := checkGit(ctx, x); err != nil {
		return "", err
	}
	if x.Kind != "worktree" || !strings.HasPrefix(x.Branch, "ghostplex/") || !validBranch(x.Branch) || !gitSHA.MatchString(x.Start) {
		return "", errResources
	}
	ref, err := gitCommand(ctx, x.Folder, "", "symbolic-ref", "HEAD")
	if err != nil || strings.TrimSpace(ref) != "refs/heads/"+x.Branch {
		return "", errors.New("Switch back to the assigned worktree branch first.")
	}
	head, err := gitHead(ctx, x)
	if err != nil {
		return "", err
	}
	detail := head + "\nBranch: " + x.Branch + "\n"
	if p.Tool == "git_stage_file" {
		old, e := worktreeFile(ctx, x, p, "")
		if e != nil {
			return "", e
		}
		return detail + old, nil
	}
	if p.Tool == "git_commit" {
		diff, e := gitCommand(ctx, x.Folder, "", "diff", "--cached", "--no-ext-diff", "--no-textconv", "--binary", head, "--")
		if e != nil {
			return "", e
		}
		if diff == "" {
			return "", errors.New("No staged changes. Stage files in this worktree first.")
		}
		return detail + "Author: GhostPlex <ghostplex@localhost>\n" + diff, nil
	}
	if _, err = gitCommand(ctx, x.Folder, "", "merge-base", "--is-ancestor", x.Start, head); err != nil || x.Start == head {
		return "", errors.New("No publishable commits based on the assigned checkout.")
	}
	merges, err := gitCommand(ctx, x.Folder, "", "rev-list", "--merges", "--max-count=1", x.Start+".."+head, "--")
	if err != nil || merges != "" {
		return "", errors.New("Only linear task branches can be reviewed for push.")
	}
	history, err := gitCommand(ctx, x.Folder, "", "log", "--no-ext-diff", "--no-textconv", "--binary", "-p", "--format=fuller", x.Start+".."+head, "--")
	if err != nil {
		return "", err
	}
	return detail + history, nil
}

func (s *session) gitOperation(ctx context.Context, x resource, parent *resource, p resourceOp, detail string) (string, error) {
	if err := checkGit(ctx, x); err != nil {
		return "", err
	}
	switch p.Tool {
	case "git_status":
		return gitCommand(ctx, x.Folder, "", "status", "--short", "--branch", "--ignore-submodules=all")
	case "git_branch":
		return gitCommand(ctx, x.Folder, "", "branch", "--list", "--no-color")
	case "git_log":
		return gitCommand(ctx, x.Folder, "", "log", "--no-ext-diff", "--no-textconv", "-15", "--format=%H %cI %s")
	case "git_diff":
		return gitCommand(ctx, x.Folder, "", "diff", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all", "HEAD", "--")
	case "git_commit", "git_push", "git_stage_file":
		if parent == nil || parent.Permission != "write" || x.Permission != "write" {
			return "", errResources
		}
		lines := strings.Split(detail, "\n")
		if len(lines) < 3 || !gitSHA.MatchString(lines[0]) {
			return "", errResources
		}
		if p.Tool == "git_stage_file" {
			return worktreeFile(ctx, x, p, strings.Join(lines[2:], "\n"))
		}
		if p.Tool == "git_commit" {
			head := lines[0]
			tree, err := gitCommand(ctx, x.Folder, "", "write-tree")
			if err != nil {
				return "", err
			}
			tree = strings.TrimSpace(tree)
			if !gitSHA.MatchString(tree) {
				return "", errResources
			}
			diff, err := gitCommand(ctx, x.Folder, "", "diff", "--no-ext-diff", "--no-textconv", "--binary", head, tree, "--")
			if err != nil || detail != head+"\nBranch: "+x.Branch+"\nAuthor: GhostPlex <ghostplex@localhost>\n"+diff {
				return "", errProposal
			}
			commit, err := gitCommand(ctx, x.Folder, "", "-c", "user.name=GhostPlex", "-c", "user.email=ghostplex@localhost", "commit-tree", tree, "-p", head, "-m", p.Title)
			if err != nil {
				return "", err
			}
			commit = strings.TrimSpace(commit)
			if !gitSHA.MatchString(commit) {
				return "", errResources
			}
			if _, err = gitCommand(ctx, x.Folder, "", "update-ref", "refs/heads/"+x.Branch, commit, head); err != nil {
				return "", err
			}
			return "Committed " + commit + " on " + x.Branch, nil
		}
		if parent.Kind != "github" || parent.Account == "" {
			return "", errResources
		}
		access, err := s.githubAccess(ctx, parent.Account)
		if err != nil {
			return "", err
		}
		var repo githubRow
		if err = access.api(ctx, "/repos/"+parent.Name, nil, &repo); err != nil {
			return "", err
		}
		if repo.Default == "" || repo.Default == x.Branch {
			return "", errors.New("Cannot push to the default branch.")
		}
		// A linked checkout may contain private, unpushed commits before the
		// reviewed task diff. Only publish if its base is already on GitHub.
		refs, err := access.git(ctx, x.Folder, "ls-remote", "--heads", "--", "https://github.com/"+parent.Name+".git")
		if err != nil || !publishedBase(ctx, x, refs) {
			return "", errors.New("Could not verify that the task base is on a GitHub branch. Check the local history and fetch remote branches before pushing.")
		}
		if _, err = access.git(ctx, x.Folder, "push", "--no-follow-tags", "--recurse-submodules=no", "--", "https://github.com/"+parent.Name+".git", lines[0]+":refs/heads/"+x.Branch); err != nil {
			return "", err
		}
		return fmt.Sprintf("Pushed %s to %s · %s", lines[0], parent.Name, x.Branch), nil
	}
	return "", errResources
}

// Only a clean, regular worktree file may be replaced. Review the whole
// current text, not just an agent-authored description of the change.
func worktreeFile(ctx context.Context, x resource, p resourceOp, reviewed string) (string, error) {
	if !safeResourcePath(p.Path) || strings.ContainsAny(p.Path, "*?[:") || strings.HasPrefix(p.Path, "-") || strings.ContainsRune(p.Body, 0) || p.Body == "" {
		return "", errResources
	}
	root, err := os.OpenRoot(x.Folder)
	if err != nil {
		return "", errResources
	}
	defer root.Close()
	dir := filepath.Dir(p.Path)
	if dir != "." {
		current := ""
		for _, part := range strings.Split(dir, "/") {
			current = filepath.Join(current, part)
			info, e := root.Lstat(current)
			if e != nil || !info.IsDir() {
				return "", errors.New("Choose an existing folder without symlinks.")
			}
		}
	}
	info, err := root.Lstat(p.Path)
	previous := "New file"
	mode := os.FileMode(0644)
	if err == nil {
		if !info.Mode().IsRegular() {
			return "", errResources
		}
		mode = info.Mode().Perm()
		old, e := localResourceFile(x, p.Path)
		if e != nil {
			return "", e
		}
		previous = "Replace current contents:\n" + old
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", errResources
	}
	status, err := gitCommand(ctx, x.Folder, "", "status", "--porcelain", "--ignored", "--", p.Path)
	if err != nil || status != "" {
		return "", errors.New("File already modified, ignored or untracked. Review it in the checkout first.")
	}
	if reviewed == "" {
		return previous, nil
	}
	if reviewed != previous {
		return "", errProposal
	}
	tmp := filepath.Join(dir, ".ghostplex-"+rand.Text())
	file, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return "", errResources
	}
	defer root.Remove(tmp)
	_, err = file.WriteString(p.Body)
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		return "", errResources
	}
	if info == nil {
		err = root.Link(tmp, p.Path)
	} else {
		err = root.Rename(tmp, p.Path)
	}
	if err != nil {
		return "", errors.New("Could not save the reviewed worktree file.")
	}
	if _, err = gitCommand(ctx, x.Folder, "", "add", "--", p.Path); err != nil {
		return "", errors.New("File written, but staging failed. Inspect the worktree before continuing.")
	}
	return "Staged " + p.Path + " on " + x.Branch, nil
}

func (s *session) inspectResource(ctx context.Context, x resource) (string, error) {
	switch x.Kind {
	case "github":
		return s.githubOperation(ctx, x, resourceOp{Tool: "github_metadata"})
	case "folder":
		f, err := os.Lstat(x.Folder)
		if err != nil || !f.IsDir() {
			return "", errResources
		}
		return "Folder available", nil
	}
	if err := checkGit(ctx, x); err != nil {
		return "", err
	}
	status, err := gitCommand(ctx, x.Folder, "", "status", "--short", "--branch", "--ignore-submodules=all")
	if err != nil || x.Kind != "worktree" {
		return status, err
	}
	if !gitSHA.MatchString(x.Start) {
		return "", errResources
	}
	diff, err := gitCommand(ctx, x.Folder, "", "diff", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all", x.Start, "--")
	if err != nil {
		return "", err
	}
	return status + "\nChanges since assignment:\n" + diff, nil
}

// Enumerate just one directory. Do not follow symlinks or expose names the
// file reader cannot open. Bound both directory work and provider output.
func localList(x resource, path string) (string, error) {
	if path != "" && !safeResourcePath(path) {
		return "", errResources
	}
	root, err := os.OpenRoot(x.Folder)
	if err != nil {
		return "", errResources
	}
	defer root.Close()
	dir := "."
	if path != "" {
		for _, part := range strings.Split(path, "/") {
			dir = filepath.Join(dir, part)
			info, err := root.Lstat(dir)
			if err != nil || !info.IsDir() {
				return "", errResources
			}
		}
	}
	f, err := root.Open(dir)
	if err != nil {
		return "", errResources
	}
	defer f.Close()
	entries, err := f.ReadDir(501)
	if err != nil && err != io.EOF {
		return "", errResources
	}
	var names []string
	for _, entry := range entries[:min(500, len(entries))] {
		name := entry.Name()
		if !safeResourcePath(filepath.Join(dir, name)) || !(entry.IsDir() || entry.Type().IsRegular()) {
			continue
		}
		if entry.IsDir() {
			name += "/"
		}
		names = append(names, name)
	}
	slices.Sort(names)
	if len(entries) > 500 {
		names = append(names, "[Listing truncated]")
	}
	return textResult([]byte(strings.Join(names, "\n")))
}
