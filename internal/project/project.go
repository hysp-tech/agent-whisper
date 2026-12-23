// Package project manages local onboarding. Only client configuration lives
// in the checkout; project state is private to the current user.
package project

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hysp-tech/ghostplex/internal/follow"
	"github.com/hysp-tech/ghostplex/internal/sac"
)

type Project struct {
	Root, Space, Binary string
}

// Resolve existing ancestors before comparing the private directory to the
// checkout. The home (and even some of its parents) may not exist yet.
func physicalPath(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if !errors.Is(err, os.ErrNotExist) || filepath.Dir(path) == path {
		return resolved, err
	}
	parent, err := physicalPath(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}

// Locate uses the physical directory, not a project name or a checkout-supplied
// pointer. Init always targets the current directory, even in a nested project.
func Locate(initialize bool) (Project, error) {
	p, err := locate(initialize, false)
	if err == nil && initialize {
		err = p.initialize()
	}
	return p, err
}

func (p Project) initialize() error {
	s, err := sac.Open(p.Space, "local", false)
	if err != nil {
		return err
	}
	return s.Close()
}

// SetupTarget reuses the nearest space, or previews a new one at cwd. It
// must not create directories or migrate the database before confirmation.
func SetupTarget() (Project, error) { return locate(false, true) }

// Keep upgraded installations on their existing private root. Moving it would
// strand running servers, whose space and hook arguments are absolute paths.
func storageHome() (string, error) {
	for _, key := range []string{"GHOSTPLEX_HOME", "AGENT_WHISPER_HOME"} {
		if home := os.Getenv(key); home != "" {
			return home, nil
		}
	}
	user, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	current, legacy := filepath.Join(user, ".ghostplex"), filepath.Join(user, ".agent-whisper")
	if _, err := os.Stat(legacy); errors.Is(err, os.ErrNotExist) {
		return current, nil
	} else if err != nil {
		return "", err
	}
	if _, err := os.Stat(current); errors.Is(err, os.ErrNotExist) {
		return legacy, nil
	} else if err != nil {
		return "", err
	}
	return "", errors.New("both ~/.ghostplex and ~/.agent-whisper exist; set GHOSTPLEX_HOME to the intended private directory")
}

func locate(initialize, setup bool) (Project, error) {
	home, err := storageHome()
	if err != nil {
		return Project{}, err
	}
	if !filepath.IsAbs(home) {
		return Project{}, errors.New("GHOSTPLEX_HOME must be absolute")
	}
	home, err = physicalPath(filepath.Clean(home))
	if err != nil {
		return Project{}, err
	}
	bin, err := executable()
	if err != nil {
		return Project{}, err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return Project{}, err
	}
	root, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return Project{}, err
	}
	var candidate Project
	for {
		space := filepath.Join(home, "projects", fmt.Sprintf("%x", sha256.Sum256([]byte(root))))
		p := Project{Root: root, Space: space, Binary: bin}
		if candidate.Root == "" {
			candidate = p
		}
		_, err := os.Stat(filepath.Join(space, "context.sqlite"))
		if initialize || (setup && (candidate.Root == root || err == nil)) {
			if rel, err := filepath.Rel(root, space); err == nil && filepath.IsLocal(rel) {
				return Project{}, errors.New("choose a GHOSTPLEX_HOME outside the project")
			}
			if initialize {
				return p, nil
			}
		}
		if err == nil {
			return p, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return Project{}, err
		}
		parent := filepath.Dir(root)
		if parent == root {
			if setup {
				return candidate, nil
			}
			return Project{}, errors.New("no GhostPlex project found; run 'ghostplex init' at the project root")
		}
		root = parent
	}
}

func executable() (string, error) {
	bin, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(bin)
}

type Binding struct {
	Thread     string            `json:"thread,omitempty"`
	Threads    map[string]string `json:"threads,omitempty"`
	Agents     []string          `json:"agents"`
	Automatic  []string          `json:"automatic,omitempty"`
	AutoRoot   string            `json:"auto_root,omitempty"`
	Pickup     []string          `json:"pickup,omitempty"`
	PickupRoot string            `json:"pickup_root,omitempty"`
}

const bindingFile = "follow.json"

func ReadBinding(space string) (Binding, error) {
	e, err := read(filepath.Join(space, bindingFile))
	if err != nil {
		return Binding{}, err
	}
	return decodeBinding(e.before)
}

func decodeBinding(data []byte) (Binding, error) {
	if data == nil {
		return Binding{}, nil
	}
	var b Binding
	if err := json.Unmarshal(data, &b); err != nil {
		return Binding{}, err
	}
	if len(b.Threads) != 0 {
		if b.Thread != "" || len(b.Threads) != len(b.Agents) {
			return Binding{}, errors.New("invalid split follow binding")
		}
		for _, agent := range b.Agents {
			if !sac.ValidLabel(b.Threads[agent]) {
				return Binding{}, errors.New("invalid follow thread")
			}
		}
	} else if !sac.ValidLabel(b.Thread) {
		return Binding{}, errors.New("invalid follow thread")
	}
	if len(b.Agents) == 0 || (len(b.Automatic) > 0 && !filepath.IsAbs(b.AutoRoot)) || (len(b.Pickup) > 0 && !filepath.IsAbs(b.PickupRoot)) {
		return Binding{}, errors.New("invalid follow binding")
	}
	if len(b.Automatic) > 0 && len(b.Pickup) > 0 && b.AutoRoot != b.PickupRoot {
		return Binding{}, errors.New("mismatched follow project roots")
	}
	for _, list := range [][]string{b.Agents, b.Automatic, b.Pickup} {
		for i, agent := range list {
			if (agent != "claude" && agent != "codex") || !slices.Contains(b.Agents, agent) || slices.Contains(list[:i], agent) {
				return Binding{}, errors.New("invalid follow agents")
			}
		}
	}
	return b, nil
}

// Check on both prompt and Stop. Narrowing or removing the MCP entry must
// also prevent a previously enabled hook from publishing a pending marker.
func (b Binding) HookPermissions(space, agent string) (checkpoints, pickup bool) {
	if !b.Auto(agent) && !b.PicksUp(agent) {
		return false, false
	}
	bin, err := executable()
	if err != nil {
		return false, false
	}
	root := b.AutoRoot
	if !b.Auto(agent) {
		root = b.PickupRoot
	}
	p := Project{Root: root, Space: space, Binary: bin}
	for _, c := range clients {
		if c.name == agent && c.hooks != "" {
			_, access, err := p.server(c)
			return err == nil && b.Auto(agent) && access == Writer,
				err == nil && b.PicksUp(agent) && root == b.PickupRoot && access != other && access != absent
		}
	}
	return false, false
}

func (b Binding) Auto(agent string) bool {
	return b.ThreadFor(agent) != "" && slices.Contains(b.Automatic, agent)
}

func (b Binding) PicksUp(agent string) bool {
	return b.ThreadFor(agent) != "" && slices.Contains(b.Pickup, agent)
}

// SetPickup changes only the private binding. Turning it off must work even
// after the client has been disconnected or its hook removed.
func (p Project) SetPickup(agent string, on bool) error {
	if agent != "claude" && agent != "codex" {
		return errors.New("pickup requires claude or codex")
	}
	e, err := read(filepath.Join(p.Space, bindingFile))
	if err != nil {
		return err
	}
	b, err := decodeBinding(e.before)
	if err != nil {
		return err
	}
	if on {
		c, err := setupClient(agent)
		if err != nil {
			return err
		}
		a, err := p.agentStatus(c, b)
		if err != nil || a.Thread == "" || a.HookMissing || a.Access == absent || a.Access == other {
			return fmt.Errorf("pickup requires a matching %s connection and managed prompt hook; check 'ghostplex doctor'", agent)
		}
		if (len(b.Pickup) > 0 && b.PickupRoot != p.Root) || (len(b.Automatic) > 0 && b.AutoRoot != p.Root) {
			return errors.New("follow project changed; check settings with 'ghostplex doctor'")
		}
		b.PickupRoot = p.Root
	}
	if b.PicksUp(agent) == on {
		return nil
	}
	b.Pickup = membership(b.Pickup, agent, on)
	if len(b.Pickup) == 0 {
		b.PickupRoot = ""
	}
	e.after, err = json.Marshal(b)
	if err != nil {
		return err
	}
	return e.apply()
}

func (b Binding) ThreadFor(agent string) string {
	if slices.Contains(b.Agents, agent) {
		if len(b.Threads) > 0 {
			return b.Threads[agent]
		}
		return b.Thread
	}
	return ""
}

func (p Project) Unfollow() error {
	err := os.Remove(filepath.Join(p.Space, bindingFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Plan all hook edits first. A conflicting client file must not partially
// activate a new binding. Installed hooks are inert until the last write.
func (p Project) Follow(thread string, preview bool) ([]string, error) {
	if !sac.ValidLabel(thread) {
		return nil, errors.New("invalid thread: use 1-64 lowercase letters, digits, dots, underscores or dashes; start with a letter or digit")
	}
	b := Binding{Thread: thread}
	var edits []edit
	for _, c := range clients {
		if c.hooks == "" {
			continue
		}
		_, state, err := p.server(c)
		if err != nil {
			return nil, err
		}
		if state == absent {
			continue
		}
		if state == other {
			return nil, fmt.Errorf("%s: existing ghostplex server does not match this installation", c.mcp)
		}
		e, err := p.managedHooks(c, b.Auto(c.name))
		if err != nil {
			return nil, err
		}
		edits = append(edits, e)
		b.Agents = append(b.Agents, c.name)
	}
	if len(edits) == 0 {
		return nil, errors.New("connect claude or codex first; Cursor and Gemini support MCP only")
	}
	if !preview {
		for _, e := range edits {
			if err := e.apply(); err != nil {
				return nil, err
			}
		}
		data, err := json.Marshal(b)
		if err != nil {
			return nil, err
		}
		if err := replace(filepath.Join(p.Space, bindingFile), data, 0600); err != nil {
			return nil, err
		}
	}
	var paths []string
	for _, e := range edits {
		paths = append(paths, e.path)
	}
	return paths, nil
}

func (p Project) Probe(agent string) (string, error) {
	b, err := ReadBinding(p.Space)
	if err != nil {
		return "", err
	}
	for _, c := range clients {
		if c.name != agent || c.hooks == "" {
			continue
		}
		e, err := p.managedHooks(c, b.Auto(c.name))
		if err != nil {
			return "", err
		}
		if b.ThreadFor(agent) == "" || e.after != nil {
			return "", fmt.Errorf("no active managed hook for %s; connect and follow a thread first", agent)
		}
		return follow.ArmProbe(p.Space, agent, b.ThreadFor(agent))
	}
	return "", errors.New("probe requires claude or codex")
}

func (p Project) Status() (string, error) {
	b, err := ReadBinding(p.Space)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	var store *sac.Store
	if len(b.Agents) != 0 {
		store, err = sac.Open(p.Space, "local", true)
		if err != nil {
			return "", err
		}
		defer store.Close()
		if b.Thread != "" {
			head, err := store.Head(context.Background(), b.Thread)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(&out, "Thread: %s at r%d\n", b.Thread, head)
		}
	}
	for _, c := range clients {
		a, err := p.agentStatus(c, b)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&out, "%s: %s", c.name, a.Access)
		if a.Thread != "" {
			if !a.HookMissing {
				mode := "incoming only"
				if a.AutoBlocked {
					mode = "automatic checkpoints blocked; check writer settings"
				} else if a.Automatic {
					mode = "automatic marked checkpoints"
				}
				fmt.Fprintf(&out, "; following %s (%s)", a.Thread, mode)
				if a.PickupBlocked {
					out.WriteString("; queue pickup blocked; check settings")
				} else if a.Pickup {
					out.WriteString("; queue pickup ON")
				}
				head, err := store.Head(context.Background(), a.Thread)
				if err != nil {
					return "", err
				}
				writeObservation(&out, a.Observation, head)
			} else {
				fmt.Fprint(&out, "; follow hook missing")
			}
		}
		out.WriteByte('\n')
	}
	if len(b.Agents) == 0 {
		out.WriteString("Follow: off\n")
	} else {
		out.WriteString("Hook output does not confirm model receipt. Try 'ghostplex probe claude' or 'ghostplex probe codex'.\n")
	}
	return out.String(), nil
}

func writeObservation(out *strings.Builder, o follow.Observation, head int64) {
	if o.Checked == "" {
		out.WriteString("\n  No timed prompt check recorded")
		if o.HighestCursor.Valid {
			fmt.Fprintf(out, "; highest saved cursor r%d", o.HighestCursor.Int64)
		}
	} else {
		fmt.Fprintf(out, "\n  Last prompt check %s; that session at r%d", o.Checked, o.Seen)
		if head > o.Seen {
			fmt.Fprintf(out, " (%d pending)", head-o.Seen)
		}
		if o.Emitted != "" {
			fmt.Fprintf(out, "\n  Last entries emitted: r%d–r%d at %s", o.First, o.Last, o.Emitted)
		}
	}
	if o.Probe != "" {
		fmt.Fprintf(out, "\n  Probe: %s", o.Probe)
	}
}
