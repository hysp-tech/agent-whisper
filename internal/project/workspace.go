package project

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// WorkspaceHome resolves the same private home as Locate, including legacy installs.
func WorkspaceHome() (string, error) {
	home, err := storageHome()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(home) {
		return "", errors.New("GHOSTPLEX_HOME must be absolute")
	}
	return physicalPath(filepath.Clean(home))
}

func projectSpace(home, root string) string {
	return filepath.Join(home, "projects", fmt.Sprintf("%x", sha256.Sum256([]byte(root))))
}

// WorkspaceProject resolves exactly one native-picked folder, never an ancestor.
// A chat-only workspace gets an empty private root separate from its databases:
// even old CLI clients can resolve it without a second routing scheme or chdir.
func WorkspaceProject(root string, create bool) (Project, error) {
	home, err := WorkspaceHome()
	if err != nil {
		return Project{}, err
	}
	if root == "" && create {
		root = filepath.Join(home, "workspace-roots", rand.Text())
		if err = os.MkdirAll(root, 0700); err != nil {
			return Project{}, err
		}
	}
	if !filepath.IsAbs(root) {
		return Project{}, errors.New("choose a workspace folder")
	}
	physical, err := filepath.EvalSymlinks(root)
	if err != nil {
		return Project{}, err
	}
	if !create && physical != root {
		return Project{}, errors.New("workspace folder changed; check its location")
	}
	if info, err := os.Stat(physical); err != nil || !info.IsDir() {
		return Project{}, errors.New("workspace folder is unavailable")
	}
	if rel, err := filepath.Rel(physical, home); err == nil && filepath.IsLocal(rel) {
		return Project{}, errors.New("choose a folder outside the GhostPlex storage home and its parents")
	}
	if rel, err := filepath.Rel(home, physical); err == nil && filepath.IsLocal(rel) && filepath.Dir(physical) != filepath.Join(home, "workspace-roots") {
		return Project{}, errors.New("cannot use private storage as a working folder")
	}
	bin, err := executable()
	if err != nil {
		return Project{}, err
	}
	p := Project{Root: physical, Space: projectSpace(home, physical), Binary: bin}
	if _, err = os.Stat(filepath.Join(p.Space, "context.sqlite")); create && errors.Is(err, os.ErrNotExist) {
		err = p.initialize()
	}
	return p, err
}
