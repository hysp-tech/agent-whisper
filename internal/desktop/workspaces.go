package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hysp-tech/ghostplex/internal/localdb"
	"github.com/hysp-tech/ghostplex/internal/project"
	"github.com/hysp-tech/ghostplex/internal/sac"
)

// Only the native picker can supply a root. IDs are opaque references, never
// paths. The registry is an index, not a replacement for the CLI's space.
type workspaceSettings struct {
	Name, Icon, Color, Description           string
	Harness, Recipient, Instructions, Memory string
	Archived                                 bool
}

type workspaceRecord struct {
	workspaceSettings
	ID, Folder string
	Version    int64
	root       string
}

var workspaceChanged = errors.New("workspace changed; refresh and try again")

func (w *workspaceSettings) validate() error {
	w.Name = strings.TrimSpace(w.Name)
	if w.Name == "" || utf8.RuneCountInString(w.Name) > 80 || strings.ContainsAny(w.Name, "\r\n\x00") {
		return errors.New("enter a workspace name of 1–80 characters")
	}
	if utf8.RuneCountInString(w.Description) > 240 || len(w.Instructions) > 4096 || len(w.Memory) > 8192 {
		return errors.New("limit the description to 240 characters, instructions to 4 KiB and memory to 8 KiB")
	}
	if !slices.Contains([]string{"", "◈", "✦", "⌂", "◎", "✎", "☕", "⚑", "◇"}, w.Icon) || !slices.Contains([]string{"", "violet", "blue", "green", "rose", "amber"}, w.Color) {
		return errors.New("choose a workspace icon and color")
	}
	if _, ok := chatHarnesses[w.Harness]; w.Harness != "" && !ok {
		return errors.New("choose a supported harness")
	}
	if w.Recipient != "" && !sac.ValidLabel(w.Recipient) {
		return errors.New("invalid handoff recipient")
	}
	return nil
}

func (s *session) startRegistry(ctx context.Context) error {
	home, err := project.WorkspaceHome()
	if err != nil {
		return err
	}
	db, err := localdb.Open(home, "registry.sqlite", false)
	if err != nil {
		return err
	}
	if _, err = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS workspaces(id TEXT PRIMARY KEY, root TEXT UNIQUE NOT NULL, settings TEXT NOT NULL, version INTEGER NOT NULL);`+resourceSchema); err != nil {
		db.Close()
		return err
	}
	s.registry = db
	name := filepath.Base(s.project.Root)
	if privateRoot(s.project.Root, home) {
		name = "Personal"
	}
	_, err = s.register(ctx, s.project, workspaceSettings{Name: name}, true)
	if err != nil {
		db.Close()
		s.registry = nil
	}
	return err
}

func privateRoot(root, home string) bool {
	return filepath.Dir(root) == filepath.Join(home, "workspace-roots")
}

func (s *session) spaceID() string { return filepath.Base(s.project.Space) }

func (s *session) register(ctx context.Context, p project.Project, settings workspaceSettings, reopen bool) (string, error) {
	id := filepath.Base(p.Space)
	raw, err := json.Marshal(settings)
	if err != nil {
		return "", err
	}
	result, err := s.registry.ExecContext(ctx, `INSERT INTO workspaces VALUES(?,?,?,1) ON CONFLICT(id) DO NOTHING`, id, p.Root, string(raw))
	if err != nil {
		return "", err
	}
	if n, _ := result.RowsAffected(); n == 0 && !reopen {
		return "", errors.New("that folder already has a workspace; open or restore it from the sidebar")
	}
	return id, nil
}

const workspaceQuery = `SELECT id,root,settings,version FROM workspaces`

func readWorkspace(row interface{ Scan(...any) error }, home string) (workspaceRecord, error) {
	var w workspaceRecord
	var raw string
	if err := row.Scan(&w.ID, &w.root, &raw, &w.Version); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return w, workspaceChanged
		}
		return w, err
	}
	if !privateRoot(w.root, home) {
		w.Folder = w.root
	}
	err := json.Unmarshal([]byte(raw), &w.workspaceSettings)
	return w, err
}

func (s *session) workspaces(ctx context.Context) ([]workspaceRecord, error) {
	home, err := project.WorkspaceHome()
	if err != nil {
		return nil, err
	}
	rows, err := s.registry.QueryContext(ctx, workspaceQuery+` ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []workspaceRecord
	for rows.Next() {
		w, err := readWorkspace(rows, home)
		if err != nil {
			return nil, err
		}
		// Sidebar refreshes never need the contents of another workspace's notes.
		if w.ID != s.spaceID() {
			w.Memory, w.Instructions = "", ""
		}
		all = append(all, w)
	}
	return all, rows.Err()
}

func (s *session) workspaceByID(ctx context.Context, id string) (workspaceRecord, error) {
	home, err := project.WorkspaceHome()
	if err != nil {
		return workspaceRecord{}, err
	}
	return readWorkspace(s.registry.QueryRowContext(ctx, workspaceQuery+` WHERE id=?`, id), home)
}

func (s *session) workspaceTarget(ctx context.Context, id string) (project.Project, error) {
	w, err := s.workspaceByID(ctx, id)
	if err != nil {
		return project.Project{}, err
	}
	if w.Archived {
		return project.Project{}, errors.New("restore this workspace first")
	}
	p, err := project.WorkspaceProject(w.root, false)
	if err != nil {
		return p, err
	}
	if filepath.Base(p.Space) != w.ID {
		return project.Project{}, workspaceChanged
	}
	return p, nil
}

// The serial bridge cannot swap sessions while a worker is still using this one.
// Canceled connection requests have no remaining UI poller to collect them.
func (s *session) checkWorkspaceIdle() error {
	s.runs()
	for _, j := range s.jobs {
		if j != nil && j.done != nil {
			return errors.New("finish or stop the current run before changing workspaces")
		}
	}
	if j := s.discovery; j != nil && j.token == "" {
		select {
		case <-j.done:
			s.discovery = nil
		default:
		}
	}
	if j := s.signIn; j != nil && j.token == "" {
		select {
		case <-j.done:
			s.signIn = nil
		default:
		}
	}
	if s.python != nil || s.gateway != nil || s.discovery != nil || s.signIn != nil || s.catalog != nil {
		return errors.New("finish the current tool or connection request before changing workspaces")
	}
	return nil
}

func (s *session) workspaceAction(ctx context.Context, r request) (any, error) {
	if s.registry == nil {
		return nil, errors.New("workspace registry unavailable")
	}
	switch r.Action {
	case "createWorkspace", "transferChat", "switchWorkspace":
		if err := s.checkWorkspaceIdle(); err != nil {
			return nil, err
		}
	}
	switch r.Action {
	case "readWorkspace":
		return s.workspaceByID(ctx, r.Destination)
	case "createWorkspace":
		if err := r.Workspace.validate(); err != nil {
			return nil, err
		}
		r.Workspace.Archived = false
		root := ""
		if r.Token != "" {
			if r.Token != s.folderToken || s.pickedFolder == "" {
				return nil, errors.New("choose the working folder again")
			}
			root = s.pickedFolder
		}
		p, err := project.WorkspaceProject(root, true)
		if err != nil {
			return nil, err
		}
		return s.register(ctx, p, r.Workspace, false)
	case "editWorkspace":
		if err := r.Workspace.validate(); err != nil {
			return nil, err
		}
		if r.Destination == s.spaceID() && r.Workspace.Archived {
			return nil, errors.New("switch to another workspace before archiving this one")
		}
		raw, err := json.Marshal(r.Workspace)
		if err != nil {
			return nil, err
		}
		result, err := s.registry.ExecContext(ctx, `UPDATE workspaces SET settings=?,version=version+1 WHERE id=? AND version=?`, string(raw), r.Destination, r.WorkspaceVersion)
		if err != nil {
			return nil, err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return nil, workspaceChanged
		}
		return nil, nil
	case "searchWorkspace":
		if r.Text == nil || strings.TrimSpace(*r.Text) == "" || len(*r.Text) > 512 {
			return nil, errors.New("enter a search term up to 512 bytes")
		}
		return s.searchWorkspace(ctx, strings.TrimSpace(*r.Text))
	case "transferChat":
		return nil, s.transferChat(ctx, r)
	case "switchWorkspace":
		p, err := s.workspaceTarget(ctx, r.Destination)
		if err != nil {
			return nil, err
		}
		// Validate the new view before dropping any previews, review tokens or reports.
		next := session{project: p, registry: s.registry, envVault: s.envVault, githubTransport: s.githubTransport, ghAPI: s.ghAPI}
		next.setChatDebug(s.debug != nil)
		v, err := next.snapshot(ctx, request{Thread: r.Thread, Private: true})
		if err != nil {
			return nil, err
		}
		*s = next
		rememberProject(p.Root)
		return v, nil
	}
	return nil, errors.New("unknown workspace action")
}

// A bare app launch can start a personal workspace without requiring a repo.
func defaultWorkspace() (project.Project, error) {
	home, err := project.WorkspaceHome()
	if err != nil {
		return project.Project{}, err
	}
	// Reuse a registered workspace when a previously linked disk is unavailable.
	if _, err = os.Stat(filepath.Join(home, "registry.sqlite")); err == nil {
		db, err := localdb.Open(home, "registry.sqlite", true)
		if err != nil {
			return project.Project{}, err
		}
		defer db.Close()
		s := session{registry: db}
		all, err := s.workspaces(context.Background())
		if err != nil {
			return project.Project{}, err
		}
		for _, w := range all {
			if !w.Archived {
				if p, err := s.workspaceTarget(context.Background(), w.ID); err == nil {
					return p, nil
				}
			}
		}
	}
	return project.WorkspaceProject("", true)
}

// Only return matching thread IDs. No excerpts, pending drafts, or cross-space
// index. A workspace that hasn't used chat yet needs no private database.
func (s *session) searchWorkspace(ctx context.Context, query string) (map[string]bool, error) {
	matches := make(map[string]bool)
	for _, source := range []struct{ file, sql string }{
		{"context.sqlite", `SELECT DISTINCT thread FROM entries WHERE instr(lower(body),lower(?1))>0`},
		{chatFile, `SELECT DISTINCT thread FROM turns WHERE instr(lower(question),lower(?1))>0 OR instr(lower(answer),lower(?1))>0`},
	} {
		if _, err := os.Stat(filepath.Join(s.project.Space, source.file)); source.file == chatFile && errors.Is(err, os.ErrNotExist) {
			continue
		}
		db, err := localdb.Open(s.project.Space, source.file, true)
		if err != nil {
			return nil, err
		}
		defer db.Close()
		rows, err := db.QueryContext(ctx, source.sql, query)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var thread string
			if err = rows.Scan(&thread); err != nil {
				return nil, err
			}
			matches[thread] = true
		}
		if err = rows.Err(); err != nil {
			return nil, err
		}
	}
	return matches, nil
}
