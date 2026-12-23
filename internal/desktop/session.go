// Package desktop presents a local project in a single, non-networked window.
package desktop

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/hysp-tech/agent-whisper/internal/project"
	"github.com/hysp-tech/agent-whisper/internal/whisper"
)

// A serial bridge serves one window and one review at a time. Neither the
// project path nor the original draft is ever accepted from the web view.
type session struct {
	project project.Project
	initial string
	current *review
}

type request struct {
	Action, Thread, To string
	whisper.DesktopPage
	ID, Base                         int64
	Through                          map[string]int64
	ReplyRev                         int64
	Token, Code                      string
	Text                             *string // omitted means keep original, including CRLF
	Objective, Constraints, Evidence string  // structured assignment instead of Text
}

type review struct {
	Draft                         whisper.Draft
	Head                          int64
	Original, Quoted, Token, Code string
	candidate                     string
}

type view struct {
	Project, Root, Space string
	whisper.Activity
	Agents []agent
}

// Deliberately omit observation internals (probe state, session cursors).
type agent struct {
	Name, Access, Thread, Checked string
	Seen                          int64
	CanAssign                     bool
}

func (s *session) snapshot(ctx context.Context, r request) (view, error) {
	if r.Thread == "" {
		r.Thread = s.initial
	}
	snap, err := s.project.DesktopSnapshot(ctx, r.Thread, r.DesktopPage)
	if err != nil {
		return view{}, err
	}
	v := view{Project: filepath.Base(s.project.Root), Root: s.project.Root, Space: s.project.Space, Activity: snap.Activity}
	for _, a := range snap.Agents {
		item := agent{Name: a.Name, Thread: a.Thread, Access: string(a.Access), Checked: a.Observation.Checked, Seen: a.Observation.Seen}
		item.CanAssign = a.Access == project.Writer || a.Access == project.ReviewOnly
		switch {
		case a.Unavailable:
			item = agent{Name: a.Name, Access: "Check settings · whisper doctor"}
		case a.HookMissing:
			item.Access += " · missing hook"
		case a.AutoBlocked:
			item.Access += " · auto blocked"
		case a.Automatic:
			item.Access += " · auto-publish on"
		}
		if !a.Unavailable && !a.HookMissing && a.Pickup {
			if a.PickupBlocked {
				item.Access += " · pickup blocked"
			} else {
				item.Access += " · pickup on"
			}
		}
		v.Agents = append(v.Agents, item)
	}
	return v, nil
}

// Assignments use the normal draft queue. Recheck project settings rather
// than trusting an old picker, and never substitute a new head for the one
// displayed when the user started writing. Propose checks it atomically.
func (s *session) assign(ctx context.Context, r request) (whisper.Proposal, error) {
	if !whisper.ValidLabel(r.Thread) {
		return whisper.Proposal{}, errors.New("provide a valid thread name")
	}
	if r.Text != nil && (r.Objective != "" || r.Constraints != "" || r.Evidence != "") {
		return whisper.Proposal{}, errors.New("choose a structured assignment or a plain brief, not both")
	}
	v, err := s.snapshot(ctx, request{Thread: r.Thread})
	if err != nil {
		return whisper.Proposal{}, err
	}
	if !slices.ContainsFunc(v.Agents, func(a agent) bool { return a.Name == r.To && a.CanAssign }) {
		return whisper.Proposal{}, errors.New("choose a project agent with review-only or read/write access")
	}
	store, err := whisper.Open(s.project.Space, "user", false)
	if err != nil {
		return whisper.Proposal{}, err
	}
	defer store.Close()
	if r.Text == nil {
		return store.Delegate(ctx, whisper.Delegation{
			Thread: r.Thread, Base: r.Base, To: r.To,
			Objective: r.Objective, Constraints: r.Constraints, Evidence: r.Evidence,
		})
	}
	return store.Propose(ctx, whisper.Publish{Thread: r.Thread, Base: r.Base, Kind: "handoff", To: r.To, Text: *r.Text})
}

func (s *session) inspect(ctx context.Context, id int64) (review, error) {
	s.current = nil
	if id <= 0 {
		return review{}, errors.New("select one pending draft")
	}
	// As in whisper review, an explicit inspection opens the local reviewer,
	// including upgrading older stores. Polling never opens a writer.
	store, err := whisper.Open(s.project.Space, "local", false)
	if err != nil {
		return review{}, err
	}
	defer store.Close()
	drafts, err := store.Drafts(ctx, id)
	if err != nil {
		return review{}, err
	}
	if len(drafts) != 1 {
		return review{}, errors.New("draft no longer pending")
	}
	d := drafts[0]
	v := review{Draft: d, Token: rand.Text(), Quoted: strconv.Quote(d.Text)}
	if d.Kind == "ack" {
		e, err := store.OriginalHandoff(ctx, d)
		if err != nil {
			return review{}, err
		}
		v.Original = fmt.Sprintf("r%d · %s → %s: %q", e.Rev, e.Agent, e.To, e.Text)
	}
	v.Head, err = store.Head(ctx, d.Thread)
	if err != nil {
		return review{}, err
	}
	s.current = &v
	return v, nil
}

func (s *session) handle(ctx context.Context, r request) (any, error) {
	switch r.Action {
	case "snapshot":
		return s.snapshot(ctx, r)
	case "seen", "reviewResult":
		store, err := whisper.Open(s.project.Space, "local", false)
		if err != nil {
			return nil, err
		}
		defer store.Close()
		if r.Action == "seen" {
			return nil, store.MarkSeen(ctx, r.Through)
		}
		return nil, store.ReviewResult(ctx, r.Thread, r.HandoffRev, r.ReplyRev)
	case "assign":
		return s.assign(ctx, r)
	case "inspect":
		return s.inspect(ctx, r.ID)
	}
	v := s.current
	if v == nil || r.Token != v.Token {
		return nil, errors.New("review expired; reopen this draft")
	}
	switch r.Action {
	case "cancel":
		s.current = nil
		return nil, nil
	case "preview":
		v.Code = ""
		if v.Head != v.Draft.Base {
			return nil, whisper.ErrConflict
		}
		candidate := v.Draft.Publish
		if r.Text != nil {
			candidate.Text = *r.Text
		}
		if err := candidate.Validate(); err != nil {
			return nil, err
		}
		v.candidate, v.Quoted = candidate.Text, strconv.Quote(candidate.Text)
		v.Token, v.Code = rand.Text(), rand.Text()[:5]
		return *v, nil
	case "publish", "discard":
		var approved *string
		if r.Action == "publish" {
			if v.Code == "" || r.Code != v.Code || r.Text != nil {
				return nil, errors.New("enter the code for the displayed version")
			}
			approved = &v.candidate
		}
		store, err := whisper.Open(s.project.Space, "local", false)
		if err != nil {
			return nil, err
		}
		defer store.Close()
		e, err := store.Resolve(ctx, v.Draft, approved)
		if err != nil {
			return nil, err
		}
		s.current = nil
		if approved == nil {
			return "Draft discarded. Nothing published.", nil
		}
		return fmt.Sprintf("Published on #%s · r%d as %s", e.Thread, e.Rev, e.Agent), nil
	default:
		return nil, errors.New("unknown dashboard action")
	}
}

// Return data, never executable script. Only the embedded main frame can call this.
func (s *session) respond(raw string) string {
	var r request
	var reply struct {
		Data  any
		Error string
	}
	err := json.Unmarshal([]byte(raw), &r)
	if err == nil {
		reply.Data, err = s.handle(context.Background(), r)
	}
	if err != nil {
		reply.Error = err.Error()
	}
	b, err := json.Marshal(reply)
	if err != nil {
		return `{"Error":"Cannot display this result"}`
	}
	return string(b)
}
