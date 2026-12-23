package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/hysp-tech/ghostplex/internal/project"
	"github.com/mattn/go-isatty"
)

func runWatch(p project.Project, thread string, once, preview bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if once {
		return watch(ctx, p, thread, preview, os.Stdout, false, nil)
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	screen := isatty.IsTerminal(os.Stdout.Fd()) && os.Getenv("TERM") != "dumb"
	return watch(ctx, p, thread, preview, os.Stdout, screen, ticker.C)
}

// A nil tick channel means a single snapshot. Never hold a SQLite transaction
// while waiting for the next tick or a slow pipe. Redraw only on change.
func watch(ctx context.Context, p project.Project, thread string, preview bool, out io.Writer, screen bool, ticks <-chan time.Time) error {
	var last string
	for {
		snap, err := p.Snapshot(ctx, thread, preview)
		if ctx.Err() != nil {
			return nil
		}
		var frame string
		if err != nil {
			if last == "" {
				return err
			}
			frame = "GhostPlex  /  Snapshot unavailable. Retrying; run 'ghostplex doctor' if this persists.\n"
		} else {
			frame = dashboard(filepath.Base(p.Root), snap, preview, screen)
		}
		if frame != last {
			prefix := ""
			if screen {
				if last == "" {
					// Leave the user's terminal history intact on exit.
					prefix = "\x1b[?1049h"
					defer io.WriteString(out, "\x1b[?1049l")
				}
				prefix += "\x1b[H\x1b[2J"
			} else if last != "" {
				prefix = "\n"
			}
			if _, err := io.WriteString(out, prefix+frame); err != nil {
				return err
			}
			last = frame
		}
		if ticks == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case _, ok := <-ticks:
			if !ok {
				return nil
			}
		}
	}
}

// Escape line breaks, terminal commands and invisible formatting characters
// before clipping, including text from other agents and local path names.
func display(s string, limit int) string {
	q := strconv.Quote(s)
	runes := []rune(q[1 : len(q)-1])
	if len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return string(runes)
}

func route(agent, to string) string {
	name := display(agent, 64)
	if to != "" {
		name += " → " + display(to, 64)
	}
	return name
}

func dashboard(name string, s project.Snapshot, preview, screen bool) string {
	var out strings.Builder
	gap := "\n"
	if screen && (preview || len(s.Tracking.Handoffs) > 0) {
		// Keep the live view compact when showing extra rows.
		gap = ""
	}
	heading := func(title string) string {
		if screen && os.Getenv("NO_COLOR") == "" {
			return "\x1b[1;36m" + title + "\x1b[0m"
		}
		return title
	}
	fmt.Fprintf(&out, "%s  /  %s  /  %s  ·  r%d", heading("GhostPlex"), display(name, 32), s.Thread, s.Head)
	if screen {
		out.WriteString("    Live · Ctrl+C to exit")
	}
	fmt.Fprintf(&out, "\n%s%s  /  settings, last post on %s and hook checks (UTC)\n", gap, heading("AGENTS"), s.Thread)
	if len(s.Agents) == 0 {
		out.WriteString("  No project connections. Run ghostplex setup.\n")
	}
	for _, a := range s.Agents {
		if a.Unavailable {
			fmt.Fprintf(&out, "  %-8s  Check settings or hook state · run ghostplex doctor\n", a.Name)
			continue
		}
		fmt.Fprintf(&out, "  %-8s  %-16s  ", a.Name, a.Access)
		if c, ok := s.LastPublished[a.Name]; ok {
			fmt.Fprintf(&out, "r%d %s  ", c.Rev, stamp(c.Created))
		} else {
			fmt.Fprintf(&out, "%-18s  ", "no posts")
		}
		switch {
		case a.Thread == "":
			out.WriteString("MCP only\n")
		case a.HookMissing:
			out.WriteString("Missing hook · run ghostplex setup\n")
		default:
			fmt.Fprintf(&out, "Following %s", a.Thread)
			switch {
			case a.AutoBlocked:
				out.WriteString(" · auto blocked")
			case a.Automatic:
				out.WriteString(" · auto-publish ON")
			}
			if a.PickupBlocked {
				out.WriteString(" · pickup blocked")
			} else if a.Pickup {
				out.WriteString(" · pickup ON")
			}
			o := a.Observation
			if o.Checked != "" {
				fmt.Fprintf(&out, " · r%d", o.Seen)
				if a.Thread == s.Thread && s.Head > o.Seen {
					fmt.Fprintf(&out, " (%d pending)", s.Head-o.Seen)
				}
				fmt.Fprintf(&out, "\n            Checked %s", display(o.Checked, 20))
				if o.Emitted != "" {
					fmt.Fprintf(&out, " · last output r%d–r%d", o.First, o.Last)
				}
			} else if o.HighestCursor.Valid {
				fmt.Fprintf(&out, " · saved r%d (no timed check)", o.HighestCursor.Int64)
			} else {
				out.WriteString(" · no check yet")
			}
			if o.Probe != "" {
				fmt.Fprintf(&out, " · probe %s", display(o.Probe, 20))
			}
			out.WriteByte('\n')
		}
	}
	fmt.Fprintf(&out, "%s%s  /  %s  ·  UTC", gap, heading("SHARED CONTEXT"), s.Thread)
	if s.Head > int64(len(s.Entries)) {
		fmt.Fprintf(&out, "  ·  latest %d", len(s.Entries))
	}
	out.WriteByte('\n')
	if s.Head == 0 {
		out.WriteString("  No published entries.\n")
	}
	for _, e := range s.Entries {
		fmt.Fprintf(&out, "  r%-5d  %s  %-22s  %s\n", e.Rev, stamp(e.Created), route(e.Agent, e.To), kindLabel(e.Kind, e.HandoffRev, e.Status))
		if preview {
			fmt.Fprintf(&out, "          \"%s\"\n", display(e.Text, 65))
		}
	}
	if len(s.Tracking.Handoffs) > 0 {
		fmt.Fprintf(&out, "%s%s  /  %s", gap, heading("HANDOFFS"), s.Thread)
		if s.Tracking.NextBefore != 0 {
			fmt.Fprintf(&out, "  ·  latest 3 · all: ghostplex handoffs %s", s.Thread)
		}
		out.WriteByte('\n')
		writeHandoffs(&out, s.Tracking.Handoffs)
	}
	fmt.Fprintf(&out, "%s%s  /  %d across all threads", gap, heading("PENDING REVIEW"), s.Pending)
	if s.Pending > 0 {
		out.WriteString("  ·  ghostplex review ID")
	}
	out.WriteByte('\n')
	if s.Pending == 0 {
		out.WriteString("  No pending drafts.\n")
	}
	for _, d := range s.Drafts {
		fmt.Fprintf(&out, "  #%d  %s  ·  %s  ·  %s at r%d", d.ID, route(d.Agent, d.To), kindLabel(d.Kind, d.HandoffRev, d.Status), display(d.Thread, 64), d.Base)
		if d.Base != d.Head {
			fmt.Fprintf(&out, " · stale (now r%d)", d.Head)
		}
		out.WriteByte('\n')
	}
	if more := s.Pending - int64(len(s.Drafts)); more > 0 {
		fmt.Fprintf(&out, "  + %d more · list all with ghostplex review\n", more)
	}
	out.WriteString(gap + "Hook output does not confirm model receipt. Try ghostplex probe CLIENT.")
	if !screen {
		out.WriteByte('\n')
	}
	return out.String()
}

func stamp(created string) string {
	if t, err := time.Parse(time.RFC3339Nano, created); err == nil {
		return t.UTC().Format("Jan 02 15:04:05")
	}
	return "—"
}
