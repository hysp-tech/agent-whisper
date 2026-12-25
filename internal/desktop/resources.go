package desktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hysp-tech/ghostplex/internal/localdb"
	"github.com/hysp-tech/ghostplex/internal/sac"
)

// Membership is workspace-local. Account handles are installation-wide. A
// thread stores opaque membership IDs, never provider tokens or filesystem paths.
const resourceSchema = `CREATE TABLE IF NOT EXISTS workspace_resources(workspace TEXT PRIMARY KEY, version INTEGER NOT NULL, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS github_accounts(id TEXT PRIMARY KEY,login TEXT NOT NULL);`
const resourceChatSchema = `CREATE TABLE IF NOT EXISTS resource_selection(thread TEXT PRIMARY KEY, generation TEXT NOT NULL, selected TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS resource_calls(turn_id INTEGER PRIMARY KEY, scope TEXT NOT NULL, outcome TEXT NOT NULL DEFAULT '');`

type resource struct {
	ID, Name, Kind, Role, Branch, Permission, Account   string
	Pinned, Discoverable, NewThreads                    bool
	CheckoutID, OwnerThread, OwnerVersion, GrantVersion string
	Managed                                             bool
	Folder, Parent, Agent, Task, Start                  string
	Health                                              string `json:",omitempty"`
}

type resourceBook struct {
	Version int64
	Policy  string
	Items   []resource
}

type resourceView struct {
	resourceBook
	Selected      map[string]string
	AutoReads     map[string]string
	Visible       map[string][]resourceHint
	thread        string
	Epoch         string
	Accounts      []githubAccount
	DeviceEnabled bool
}

var errResources = errors.New("Repository access changed. Reopen Repos and check the selection.")
var repoName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]{0,38}/[a-zA-Z0-9_.-]{1,100}$`)
var branchName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_./-]{0,149}$`)

func validBranch(name string) bool {
	if !branchName.MatchString(name) || strings.Contains(name, "..") || strings.HasSuffix(name, ".") || name == "HEAD" {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

func normalizeRepo(input string) (string, error) {
	name := strings.TrimSpace(input)
	if u, err := url.Parse(name); err == nil && u.IsAbs() {
		if u.Scheme != "https" || !strings.EqualFold(u.Host, "github.com") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" {
			return "", errors.New("Use an HTTPS github.com repository URL without credentials or query parameters.")
		}
		name = strings.TrimPrefix(u.Path, "/")
	}
	name = strings.TrimSuffix(strings.TrimSuffix(name, "/"), ".git")
	if !repoName.MatchString(name) || strings.HasSuffix(name, "/.") || strings.HasSuffix(name, "/..") {
		return "", errors.New("Enter owner/repository or an HTTPS GitHub repository URL.")
	}
	return strings.ToLower(name), nil
}

func folderResource(path string) resource {
	kind := "folder"
	if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
		kind = "git"
	}
	return resource{ID: rand.Text(), Folder: path, Name: filepath.Base(path), Kind: kind, Permission: "read"}
}

func (s *session) resourceBook(ctx context.Context) (resourceBook, error) {
	var b resourceBook
	var raw string
	var version int64
	err := s.registry.QueryRowContext(ctx, `SELECT version,data FROM workspace_resources WHERE workspace=?`, s.spaceID()).Scan(&version, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		w, e := s.workspaceByID(ctx, s.spaceID())
		if e != nil {
			return b, e
		}
		b.Policy = "review"
		if w.Folder != "" {
			r := folderResource(w.Folder)
			r.ID = "linked"
			b.Items = []resource{r}
		}
		return b, nil
	}
	if err != nil {
		return b, err
	}
	err = json.Unmarshal([]byte(raw), &b)
	b.Version = version
	return b, err
}

func (b resourceBook) lookup(id string) *resource {
	for i := range b.Items {
		if b.Items[i].ID == id {
			return &b.Items[i]
		}
	}
	return nil
}

func (s *session) resourceView(ctx context.Context, thread string) (*resourceView, error) {
	if s.registry == nil || !sac.ValidLabel(thread) {
		return nil, errResources
	}
	b, err := s.resourceBook(ctx)
	if err != nil {
		return nil, err
	}
	v := &resourceView{resourceBook: b, thread: thread, Selected: map[string]string{}, AutoReads: map[string]string{}, Visible: map[string][]resourceHint{}, DeviceEnabled: githubClientID() != ""}
	if v.Accounts, err = s.githubAccounts(ctx); err != nil {
		return nil, err
	}
	var generation, raw string
	if _, err = os.Stat(filepath.Join(s.project.Space, chatFile)); err == nil {
		db, e := localdb.Open(s.project.Space, chatFile, true)
		if e != nil {
			return nil, e
		}
		defer db.Close()
		var has bool
		if e = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='resource_selection')`).Scan(&has); e != nil {
			return nil, e
		}
		if has {
			e = db.QueryRowContext(ctx, `SELECT generation,selected FROM resource_selection WHERE thread=?`, thread).Scan(&generation, &raw)
			if e == nil {
				if json.Unmarshal([]byte(raw), &v.Selected) != nil {
					return nil, errResources
				}
			} else if !errors.Is(e, sql.ErrNoRows) {
				return nil, e
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for id, saved := range v.Selected {
		x := b.lookup(id)
		selection, ownerVersion, _ := strings.Cut(saved, "@")
		mode, grant, _ := strings.Cut(selection, ":")
		if x == nil || x.OwnerVersion != ownerVersion || (mode != "thread" && mode != "pin") || x.OwnerThread != "" && x.OwnerThread != thread {
			delete(v.Selected, id)
			continue
		}
		v.Selected[id] = mode
		agent, version, ok := strings.Cut(grant, ":")
		if _, known := chatHarnesses[agent]; ok && known && version == x.GrantVersion && (x.Agent == "" || x.Agent == agent) {
			v.AutoReads[id] = agent
		}
	}
	for i := range b.Items {
		r := &b.Items[i]
		if r.Folder != "" {
			r.Health = "Local"
		} else if r.Account == "" {
			r.Health = "Anonymous"
		} else {
			r.Health = "Reconnect account"
			for _, a := range v.Accounts {
				if a.ID == r.Account {
					r.Health = "@" + a.Login
					if a.cli() {
						r.Health += " · GitHub CLI"
					}
				}
			}
		}
	}
	for agent := range chatHarnesses {
		v.Visible[agent] = v.hints(agent)
	}
	v.Epoch = s.resourceEpoch(thread, b.Version, generation)
	return v, nil
}

func (s *session) resourceEpoch(thread string, version int64, generation string) string {
	if version == 0 && generation == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d:%s", s.spaceID(), thread, version, generation))))
}

func (s *session) saveBook(ctx context.Context, b resourceBook) error {
	if len(b.Items) > 100 {
		return errors.New("Limit each workspace to 100 resources.")
	}
	for i := range b.Items {
		b.Items[i].Health = ""
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	result, err := s.registry.ExecContext(ctx, `INSERT INTO workspace_resources VALUES(?,1,?) ON CONFLICT(workspace) DO UPDATE SET data=excluded.data,version=version+1 WHERE version=?`, s.spaceID(), string(raw), b.Version)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return errResources
	}
	return nil
}

func (s *session) saveSelection(ctx context.Context, thread string, v *resourceView) error {
	if len(v.Selected) > 16 {
		return errors.New("Select up to 16 resources per thread.")
	}
	if err := prepareChat(ctx, s.project.Space); err != nil {
		return err
	}
	db, err := localdb.Open(s.project.Space, chatFile, false)
	if err != nil {
		return err
	}
	defer db.Close()
	// Preserve the original string map on disk. Extra fields bind optional
	// automatic reads to one harness and this revision of the resource.
	saved := map[string]string{}
	for id, mode := range v.Selected {
		if agent := v.AutoReads[id]; agent != "" {
			mode += ":" + agent + ":" + v.lookup(id).GrantVersion
		}
		if version := v.lookup(id).OwnerVersion; version != "" {
			mode += "@" + version
		}
		saved[id] = mode
	}
	raw, _ := json.Marshal(saved)
	generation := rand.Text()
	_, err = db.ExecContext(ctx, `INSERT OR REPLACE INTO resource_selection VALUES(?,?,?)`, thread, generation, string(raw))
	if err == nil {
		v.Epoch = s.resourceEpoch(thread, v.Version, generation)
	}
	return err
}

func (s *session) resourceAction(ctx context.Context, r request) (any, error) {
	if s.registry == nil || !sac.ValidLabel(r.Thread) {
		return nil, errResources
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if strings.HasPrefix(r.Action, "github") {
		return s.githubAction(ctx, r)
	}
	if r.Action == "resources" {
		return s.resourceView(ctx, r.Thread)
	}
	lock, err := s.chatLock(r.Thread)
	if err != nil {
		return nil, errors.New("Finish the current reply before changing repository access.")
	}
	defer lock.Close()
	v, err := s.resourceView(ctx, r.Thread)
	if err != nil {
		return nil, err
	}
	if r.ResourceEpoch != v.Epoch {
		return nil, errResources
	}
	b := v.resourceBook
	item := b.lookup(r.Resource.ID)
	// A running tree belongs to exactly one task, even across windows.
	if item != nil && (r.Action == "resourceRemove" || r.Action == "resourceEdit" || r.Action == "resourceTransfer") {
		for _, x := range b.Items {
			if x.Kind == "worktree" && (x.ID == item.ID || x.Parent == item.ID) {
				lease, e := s.lockTree(x)
				if e != nil {
					return nil, e
				}
				defer lease.Close()
			}
		}
	}
	switch r.Action {
	case "resourceGHCheck":
		return s.checkGH(ctx, r, v)
	case "resourceGHApply":
		return s.applyGH(ctx, r, v)
	case "resourcePolicy":
		if !slices.Contains([]string{"fixed", "review", "auto"}, r.Mode) {
			return nil, errResources
		}
		b.Policy = r.Mode
	case "resourceAdd":
		if r.Token != "" {
			path, err := s.pickedResourceFolder(r.Token)
			if err != nil {
				return nil, err
			}
			for _, old := range b.Items {
				if old.Folder == path {
					return nil, errors.New("Folder already added.")
				}
			}
			b.Items = append(b.Items, folderResource(path))
		} else {
			if len(r.Repositories) == 0 || len(r.Repositories) > 100 || !v.hasAccount(r.Resource.Account) {
				return nil, errResources
			}
			for _, input := range r.Repositories {
				name, e := normalizeRepo(input)
				if e != nil {
					return nil, e
				}
				if slices.ContainsFunc(b.Items, func(old resource) bool { return old.Kind == "github" && old.Name == name }) {
					return nil, fmt.Errorf("%s is already in this workspace", name)
				}
				b.Items = append(b.Items, resource{ID: rand.Text(), Name: name, Kind: "github", Permission: "read", Account: r.Resource.Account})
			}
		}
	case "resourceAutoReads":
		if item == nil || v.Selected[item.ID] == "" || item.Kind == "worktree" && item.OwnerThread != r.Thread {
			return nil, errResources
		}
		if r.Enabled {
			if _, ok := chatHarnesses[r.Client]; !ok || !v.allowed(resourceOp{ID: item.ID, Tool: "resource_status"}, r.Client) {
				return nil, errResources
			}
			v.AutoReads[item.ID] = r.Client
		} else {
			delete(v.AutoReads, item.ID)
		}
		return nil, s.saveSelection(ctx, r.Thread, v)
	case "resourceSelect":
		if item == nil || item.OwnerThread != "" && item.OwnerThread != r.Thread || !slices.Contains([]string{"", "thread", "pin"}, r.Mode) {
			return nil, errResources
		}
		if r.Mode == "" {
			delete(v.Selected, item.ID)
		} else {
			v.Selected[item.ID] = r.Mode
		}
		return nil, s.saveSelection(ctx, r.Thread, v)
	case "resourceEdit":
		x := r.Resource
		if item == nil || len(x.Role) > 240 || strings.ContainsAny(x.Role, "\r\n\x00") || !slices.Contains([]string{"read", "propose", "write"}, x.Permission) {
			return nil, errors.New("Choose a permission and a short role (240 bytes or less).")
		}
		if item.Kind == "github" {
			if x.Branch != "" && !validBranch(x.Branch) {
				return nil, errors.New("Enter a valid branch or leave blank for the default.")
			}
			if !v.hasAccount(x.Account) {
				return nil, errResources
			}
			if item.Account != x.Account || item.Branch != x.Branch {
				item.GrantVersion = rand.Text()
			}
			item.Branch, item.Account = x.Branch, x.Account
		}
		item.NewThreads = x.NewThreads && item.Kind != "worktree"
		defaults := 0
		for _, a := range b.Items {
			if a.NewThreads {
				defaults++
			}
		}
		if defaults > 16 {
			return nil, errors.New("Choose up to 16 defaults for new threads.")
		}
		item.Role, item.Permission, item.Pinned, item.Discoverable = x.Role, x.Permission, x.Pinned, x.Discoverable
	case "resourceMap", "resourceClone", "resourceUnmap":
		if item == nil || item.Kind != "github" {
			return nil, errResources
		}
		if r.Action == "resourceUnmap" {
			item.CheckoutID = ""
			break
		}
		if item.CheckoutID != "" {
			return nil, errors.New("Unlink the current checkout first.")
		}
		if err := s.mapCheckout(ctx, &b, item, r); err != nil {
			return nil, err
		}
	case "resourceTransfer":
		if _, ok := chatHarnesses[r.Client]; !ok || item == nil || item.Kind != "worktree" {
			return nil, errResources
		}
		if err := s.checkTree(ctx, *item); err != nil {
			return nil, err
		}
		// A round trip to another thread must not restore an old selection.
		if item.OwnerThread != r.Thread {
			item.OwnerVersion = rand.Text()
		}
		item.Agent, item.OwnerThread, item.GrantVersion = r.Client, r.Thread, rand.Text()
		item.Discoverable = false
	case "resourceRemove":
		if item == nil {
			return nil, errResources
		}
		for i := range b.Items {
			if b.Items[i].CheckoutID == item.ID {
				b.Items[i].CheckoutID = ""
			}
		}
		b.Items = slices.DeleteFunc(b.Items, func(x resource) bool { return x.ID == r.Resource.ID || x.Parent == r.Resource.ID })
	case "resourceInspect":
		if item == nil {
			return nil, errResources
		}
		return s.inspectResource(ctx, *item)
	case "resourceCheckout":
		if item == nil || len(b.Items) >= 100 {
			return nil, errResources
		}
		source := *item
		if item.CheckoutID != "" {
			local := b.lookup(item.CheckoutID)
			if local == nil || local.Kind != "git" {
				return nil, errResources
			}
			if err := verifyOrigin(ctx, *local, item.Name); err != nil {
				return nil, err
			}
			source.Folder = local.Folder
		}
		child, e := s.checkout(ctx, source, r)
		if e != nil {
			return nil, e
		}
		b.Items = append(b.Items, child)
	case "resourceReview", "resourceRun":
		return s.resourceCall(ctx, r, v)
	default:
		return nil, errResources
	}
	return nil, s.saveBook(ctx, b)
}

// Defaults apply only to a newly created Desktop thread, never to transferred
// conversations, previously opened threads or agent-created topics.
func (s *session) seedResources(ctx context.Context, thread string) error {
	lock, err := s.chatLock(thread)
	if err != nil {
		return err
	}
	defer lock.Close()
	v, err := s.resourceView(ctx, thread)
	if err != nil {
		return err
	}
	if len(v.Selected) > 0 {
		return nil
	}
	for _, x := range v.Items {
		if x.NewThreads && x.Kind != "worktree" && v.hasAccount(x.Account) {
			v.Selected[x.ID] = "thread"
		}
	}
	if len(v.Selected) == 0 {
		return nil
	}
	if err = prepareChat(ctx, s.project.Space); err != nil {
		return err
	}
	db, err := localdb.Open(s.project.Space, chatFile, false)
	if err != nil {
		return err
	}
	defer db.Close()
	raw, _ := json.Marshal(v.Selected)
	_, err = db.ExecContext(ctx, `INSERT OR IGNORE INTO resource_selection SELECT ?,?,? WHERE NOT EXISTS(SELECT 1 FROM turns WHERE thread=?)`, thread, rand.Text(), string(raw), thread)
	return err
}
