package project

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/hysp-tech/agent-whisper/internal/whisper"
)

// Only changes explicitly requested in the thread editor are applied. Check
// the old mode too: a stale dialog must not silently disable a new opt-in.
type SubscriptionChange struct {
	Agent, From               string
	Automatic, Pickup, Follow bool
}

// A single destination keeps the original on-disk format. Split bindings
// have no shared thread, so older hook binaries fail closed instead of
// accidentally delivering one agent's context to another.
func (b *Binding) setThreads(destinations map[string]string) {
	b.Threads = nil
	b.Thread = ""
	for _, agent := range b.Agents {
		if b.Thread != "" && destinations[agent] != b.Thread {
			b.Thread = ""
			b.Threads = destinations
			return
		}
		b.Thread = destinations[agent]
	}
}

func (p Project) canReceive(c client) bool {
	if c.hooks == "" {
		return false
	}
	e, err := p.managedHooks(c, false)
	return err == nil && e.after == nil
}

// SetSubscriptions never installs commands, enables automatic publishing or
// moves a second agent implicitly. Pausing leaves installed hooks inert.
func (p Project) SetSubscriptions(thread string, changes []SubscriptionChange) error {
	if !whisper.ValidLabel(thread) || len(changes) == 0 {
		return errors.New("choose a thread and an agent")
	}
	e, err := read(filepath.Join(p.Space, bindingFile))
	if err != nil {
		return err
	}
	b, err := decodeBinding(e.before)
	if err != nil {
		return err
	}
	destinations := make(map[string]string)
	for _, agent := range b.Agents {
		destinations[agent] = b.ThreadFor(agent)
	}
	seen := make(map[string]bool)
	for _, change := range changes {
		name := change.Agent
		if (name != "claude" && name != "codex") || seen[name] {
			return errors.New("choose each supported agent once")
		}
		seen[name] = true
		if b.ThreadFor(name) != change.From || b.Auto(name) != change.Automatic || b.PicksUp(name) != change.Pickup || (change.From == thread) == change.Follow {
			return errors.New("Follow settings changed; reopen thread settings")
		}
		if change.Follow {
			c, err := setupClient(name)
			if err != nil {
				return err
			}
			_, access, err := p.server(c)
			if err != nil || access == other || access == absent || !p.canReceive(c) {
				return fmt.Errorf("%s needs a matching project connection and managed prompt hook; run whisper setup", name)
			}
			destinations[name] = thread
		} else {
			delete(destinations, name)
			b.Pickup = membership(b.Pickup, name, false)
		}
		b.Agents = membership(b.Agents, name, change.Follow)
		b.Automatic = membership(b.Automatic, name, false)
	}
	if len(b.Agents) == 0 {
		if err := e.check(); err != nil {
			return err
		}
		return p.Unfollow()
	}
	if len(b.Automatic) == 0 {
		b.AutoRoot = ""
	}
	if len(b.Pickup) == 0 {
		b.PickupRoot = ""
	}
	b.setThreads(destinations)
	e.after, err = json.Marshal(b)
	if err != nil {
		return err
	}
	return e.apply()
}
