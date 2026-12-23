package project

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Choice describes one candidate, not proof a client session is running.
type Choice struct {
	Name, Label             string
	Detected, Selected      bool
	Existing, Access        Access
	HasHooks, Receive, Auto bool
}

func (c Choice) Global() bool { return isGlobal(c.Name) }
func (c Choice) Configured() bool {
	return c.Existing == Writer || c.Existing == Reader || c.Existing == ReviewOnly
}
func (c Choice) Conflict() bool { return c.Existing == other }

// Discovery checks executable and app paths only. In particular it doesn't
// launch clients or open global settings.
func detected(name string) bool {
	if name != "desktop" {
		if _, err := exec.LookPath(name); err == nil {
			return true
		}
	}
	if runtime.GOOS != "darwin" {
		return false
	}
	app := map[string]string{"claude": "Claude.app", "desktop": "Claude.app", "codex": "Codex.app", "cursor": "Cursor.app"}[name]
	if app == "" {
		return false
	}
	home, _ := os.UserHomeDir()
	for _, dir := range []string{"/Applications", filepath.Join(home, "Applications")} {
		if info, err := os.Stat(filepath.Join(dir, app)); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

type Setup struct {
	project Project
	Choices []Choice
	binding edit
	current Binding
}

func (p Project) Discover() (*Setup, error) {
	if home, err := os.UserHomeDir(); err == nil {
		physical, err := filepath.EvalSymlinks(home)
		if err == nil && physical == p.Root {
			return nil, errors.New("choose a project folder, not your home directory")
		}
	}
	binding, err := read(filepath.Join(p.Space, bindingFile))
	if err != nil {
		return nil, err
	}
	b, err := decodeBinding(binding.before)
	if err != nil {
		return nil, err
	}
	s := &Setup{project: p, binding: binding, current: b}
	labels := map[string]string{"claude": "Claude Code", "codex": "Codex", "cursor": "Cursor", "gemini": "Gemini CLI"}
	for _, c := range clients {
		_, state, err := p.server(c)
		if err != nil {
			state = other
		}
		choice := Choice{
			Name: c.name, Label: labels[c.name], Detected: detected(c.name),
			Existing: state, Access: state, HasHooks: c.hooks != "",
			Receive: b.ThreadFor(c.name) != "", Auto: b.Auto(c.name) && state == Writer,
		}
		choice.Selected = state != other && (state != absent || choice.Detected || choice.Receive)
		if state == absent {
			choice.Access = ReviewOnly
			choice.Receive = choice.HasHooks
		}
		s.Choices = append(s.Choices, choice)
	}
	if runtime.GOOS == "darwin" {
		s.Choices = append(s.Choices, Choice{Name: "desktop", Label: "Claude Desktop Chat (global)", Detected: detected("desktop"), Access: Reader})
	}
	s.Choices = append(s.Choices, Choice{Name: "muse", Label: "Muse Code (global)", Detected: detected("muse"), Access: Reader})
	return s, nil
}

func (s *Setup) Thread() string {
	if s.current.Thread != "" {
		return s.current.Thread
	}
	return "main"
}

func (s *Setup) ThreadFor(name string) string {
	if thread := s.current.ThreadFor(name); thread != "" {
		return thread
	}
	return s.Thread()
}

func setupClient(name string) (client, error) {
	for _, c := range clients {
		if c.name == name {
			return c, nil
		}
	}
	if name == "muse" {
		dir := os.Getenv("XDG_CONFIG_HOME")
		if dir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return client{}, err
			}
			dir = filepath.Join(home, ".config")
		}
		if !filepath.IsAbs(dir) {
			return client{}, errors.New("Muse Code requires an absolute config directory")
		}
		return client{name: name, mcp: filepath.Join(dir, "muse", "settings.json")}, nil
	}
	if name != "desktop" || runtime.GOOS != "darwin" {
		return client{}, errors.New("unsupported client")
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return client{}, errors.New("cannot locate Claude Desktop settings")
	}
	dir := filepath.Join(home, "Library", "Application Support", "Claude")
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return client{}, errors.New("default Claude Desktop profile not found; open Claude Desktop first")
	}
	return client{name: name, mcp: filepath.Join(dir, "claude_desktop_config.json")}, nil
}

// A plan holds the exact snapshots previewed in the terminal, not instructions
// to re-merge later against possibly different files.
type SetupPlan struct {
	project               Project
	targets               []client
	edits                 []edit
	binding               edit
	removeBinding         bool
	Preview, Confirmation string
	ExpandsGlobal         bool
}

func (s *Setup) Plan() (*SetupPlan, error) {
	p := s.project
	plan := &SetupPlan{project: p, binding: s.binding, Confirmation: "apply"}
	b := s.current
	b.Agents, b.Automatic = slices.Clone(b.Agents), slices.Clone(b.Automatic)
	b.Pickup = slices.Clone(b.Pickup)
	var auto, global bool
	var out strings.Builder
	fmt.Fprintf(&out, "\nReview setup\n  Project: %q\n  Initialize or reuse space: %q\n  Executable: %q\n", p.Root, p.Space, p.Binary)
	for _, choice := range s.Choices {
		if !choice.Selected {
			continue
		}
		c, err := setupClient(choice.Name)
		if err != nil {
			return nil, err
		}
		if choice.Global() {
			if choice.Receive || choice.Auto {
				return nil, errors.New("global connections do not support prompt hooks")
			}
			edits, previous, err := p.planGlobal(c, choice.Access)
			if err != nil {
				return nil, err
			}
			if choice.Existing != "" && choice.Existing != previous {
				return nil, fmt.Errorf("%s settings changed; retry setup", choice.Label)
			}
			if previous == absent || (previous == Reader && choice.Access == ReviewOnly) {
				plan.ExpandsGlobal = true
			}
			fmt.Fprintf(&out, "  %s: %s → %s\n", choice.Label, previous, choice.Access)
			scope, identity := "Claude Desktop chats", "claude, sharing Claude Code’s inbox"
			if c.name == "muse" {
				scope, identity = "Muse Code sessions, including those in other projects,", "muse"
			}
			fmt.Fprintf(&out, "  GLOBAL: all %s can read every published thread in this space.\n", scope)
			if choice.Access == ReviewOnly {
				fmt.Fprintf(&out, "  Can draft replies and handoffs as %s. Only you can publish these drafts.\n", identity)
			}
			out.WriteString("  No direct publishing or hooks. The dashboard will recheck this global connection.\n")
			plan.targets = append(plan.targets, c)
			plan.edits = append(plan.edits, edits...)
			global = true
			continue
		}
		e, _, err := p.planServer(c, choice.Access)
		if err != nil {
			return nil, err
		}
		if choice.Configured() && e.after != nil {
			return nil, fmt.Errorf("%s: server removed during setup; retry", c.name)
		}
		plan.targets = append(plan.targets, c)
		plan.edits = append(plan.edits, e)
		fmt.Fprintf(&out, "  %s: %s\n", choice.Label, choice.Access)
		if choice.Auto && (!choice.Receive || choice.Access != Writer || c.hooks == "") {
			return nil, fmt.Errorf("%s: automatic publishing requires incoming updates and direct write access", c.name)
		}
		if c.hooks == "" {
			continue
		}
		b.Agents = membership(b.Agents, c.name, choice.Receive)
		b.Automatic = membership(b.Automatic, c.name, choice.Auto)
		if !choice.Receive {
			b.Pickup = membership(b.Pickup, c.name, false)
			if len(b.Pickup) == 0 {
				b.PickupRoot = ""
			}
			out.WriteString("    Automatic updates off\n")
			continue
		}
		hook, err := p.managedHooks(c, choice.Auto)
		if err != nil {
			return nil, err
		}
		plan.edits = append(plan.edits, hook)
		fmt.Fprintf(&out, "    UserPromptSubmit: receive %s\n", s.ThreadFor(c.name))
		if b.PicksUp(c.name) {
			out.WriteString("    Keep queue pickup: handoff and result metadata across threads\n")
		}
		if choice.Auto {
			out.WriteString("    Stop: AUTO-PUBLISH marked summaries to all readers without further review.\n")
			auto = true
		}
	}
	if len(plan.targets) == 0 {
		return nil, errors.New("no clients selected; run ghostplex setup and choose a client")
	}
	if auto {
		plan.Confirmation += " auto"
	}
	if global {
		plan.Confirmation += " global"
	}
	if !slices.Equal(b.Agents, s.current.Agents) || !slices.Equal(b.Automatic, s.current.Automatic) {
		if len(b.Agents) == 0 {
			plan.removeBinding = true
		} else {
			destinations := make(map[string]string)
			for _, agent := range b.Agents {
				destinations[agent] = s.ThreadFor(agent)
			}
			b.setThreads(destinations)
			b.AutoRoot = ""
			if len(b.Automatic) > 0 {
				b.AutoRoot = p.Root
			}
			data, err := json.Marshal(b)
			if err != nil {
				return nil, err
			}
			plan.binding.after = data
		}
	}
	for _, e := range plan.edits {
		action := "keep"
		if e.after != nil {
			action = "merge"
			if e.before == nil {
				action = "create"
			}
		}
		fmt.Fprintf(&out, "  %-7s %q\n", action, e.path)
	}
	if plan.removeBinding {
		fmt.Fprintf(&out, "  remove  %q (pause Follow)\n", plan.binding.path)
	} else if plan.binding.after != nil {
		fmt.Fprintf(&out, "  update  %q\n", plan.binding.path)
	}
	out.WriteString("All readers can see all published threads. Receiving context may send it to a remote model.\n")
	plan.Preview = out.String()
	return plan, nil
}

func membership(list []string, name string, on bool) []string {
	i := slices.Index(list, name)
	if on && i < 0 {
		return append(list, name)
	}
	if !on && i >= 0 {
		return slices.Delete(list, i, i+1)
	}
	return list
}

func (plan *SetupPlan) Apply(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := plan.binding.check(); err != nil {
		return "", err
	}
	for _, e := range plan.edits {
		if err := e.check(); err != nil {
			return "", err
		}
	}
	if err := plan.project.initialize(); err != nil {
		return "", err
	}
	for _, e := range plan.edits {
		if err := e.apply(); err != nil {
			return "", fmt.Errorf("setup interrupted; check files and rerun setup: %w", err)
		}
	}
	if plan.removeBinding {
		if err := plan.binding.check(); err != nil {
			return "", err
		}
		if err := plan.project.Unfollow(); err != nil {
			return "", err
		}
	} else if err := plan.binding.apply(); err != nil {
		return "", err
	}
	return plan.project.doctor(ctx, plan.targets)
}
