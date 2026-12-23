package project

import (
	"context"
	"errors"
	"slices"

	"github.com/hysp-tech/agent-whisper/internal/follow"
	"github.com/hysp-tech/agent-whisper/internal/whisper"
)

// AgentStatus describes project settings and recorded hook output, never
// whether a vendor client is running or a model read an entry.
type AgentStatus struct {
	Name, Thread  string
	Access        Access
	Observation   follow.Observation
	Automatic     bool
	AutoBlocked   bool
	Pickup        bool
	PickupBlocked bool
	HookMissing   bool
	CanFollow     bool
	Unavailable   bool
}

func (p Project) agentStatus(c client, b Binding) (AgentStatus, error) {
	_, access, err := p.server(c)
	a := AgentStatus{Name: c.name, Access: access, Thread: b.ThreadFor(c.name), Automatic: b.Auto(c.name), Pickup: b.PicksUp(c.name)}
	if err != nil || a.Thread == "" {
		return a, err
	}
	a.AutoBlocked = a.Automatic && (access != Writer || b.AutoRoot != p.Root)
	a.PickupBlocked = a.Pickup && (access == absent || access == other || b.PickupRoot != p.Root)
	e, err := p.managedHooks(c, a.Automatic)
	if err != nil || e.after != nil {
		a.HookMissing = true
		return a, err
	}
	a.Observation, err = follow.Inspect(p.Space, c.name, a.Thread)
	return a, err
}

type Snapshot struct {
	whisper.Activity
	Agents []AgentStatus
}

// Snapshot resolves the binding on each refresh. A pinned thread changes the
// history view only; observations always refer to the actual Follow binding.
func (p Project) Snapshot(ctx context.Context, thread string, preview bool) (Snapshot, error) {
	return p.snapshot(ctx, thread, preview, nil)
}

func (p Project) DesktopSnapshot(ctx context.Context, thread string, page whisper.DesktopPage) (Snapshot, error) {
	return p.snapshot(ctx, thread, true, &page)
}

func (p Project) snapshot(ctx context.Context, thread string, preview bool, page *whisper.DesktopPage) (Snapshot, error) {
	b, err := ReadBinding(p.Space)
	if err != nil {
		return Snapshot{}, errors.New("cannot read follow.json; run 'whisper doctor'")
	}
	thread = b.ViewThread(thread)
	s, err := whisper.Open(p.Space, "local", true)
	if err != nil {
		return Snapshot{}, err
	}
	defer s.Close()
	var names []string
	for _, c := range clients {
		names = append(names, c.name)
	}
	activity, err := s.ReadActivity(ctx, thread, preview, page, names...)
	if err != nil {
		return Snapshot{}, err
	}
	snap := Snapshot{Activity: activity}
	for _, c := range clients {
		a, err := p.agentStatus(c, b)
		// One malformed client file should not hide the other connections
		// or expose any of its contents in a repeatedly printed dashboard.
		if err != nil || a.Access == other {
			a.Unavailable = true
		} else if a.Access == absent && a.Thread == "" {
			continue
		}
		if page != nil && !a.Unavailable && a.Access != absent && c.hooks != "" {
			a.CanFollow = (a.Thread != "" && !a.HookMissing) || p.canReceive(c)
		}
		// CLI Follow can name an empty thread with no database row. Keep it
		// reachable in the sidebar when another thread is selected.
		if page != nil && a.Thread != "" && !slices.ContainsFunc(snap.Threads, func(t whisper.ThreadSummary) bool { return t.Name == a.Thread }) {
			snap.Threads = append(snap.Threads, whisper.ThreadSummary{Name: a.Thread})
		}
		snap.Agents = append(snap.Agents, a)
	}
	return snap, nil
}

// ViewThread chooses a read-only view without changing the Follow binding.
func (b Binding) ViewThread(thread string) string {
	if thread == "" {
		thread = b.Thread
	}
	if thread == "" || thread == "." {
		thread = "main"
	}
	return thread
}
