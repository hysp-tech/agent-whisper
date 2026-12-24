package desktop

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/hysp-tech/ghostplex/internal/capsule"
	"github.com/hysp-tech/ghostplex/internal/sac"
)

type capsulePreview struct {
	Text    string
	Count   int
	Warning string
}

func (s *session) capsule(ctx context.Context, r request) (any, error) {
	store, err := sac.Open(s.project.Space, "local", true)
	if err != nil {
		return nil, err
	}
	defer store.Close()
	v, err := store.PublishedExchange(ctx, r.Thread, r.HandoffRev)
	if err != nil {
		return nil, err
	}
	if v.Head != r.Base {
		return nil, sac.ErrConflict
	}
	h := v.Entries[0]
	if h.To != r.To || h.To == "user" || h.To == "local" {
		return nil, errors.New("check the handoff recipient")
	}
	if h.To == "muse" && !s.project.MuseApp() {
		return nil, errors.New("enable Muse app in Connections first")
	}
	accepted := len(v.Entries) == 2 && v.Entries[1].Status == "accepted"
	if len(v.Entries) != 1 && !accepted {
		return nil, errors.New("this handoff is already resolved")
	}
	target := capsule.Target{Brief: h, Head: v.Head, Accepted: accepted}
	if r.Action == "capsuleReply" {
		return s.importReply(ctx, target, r)
	}
	if r.Action == "capsulePosts" {
		through := v.Head
		if r.Before < 0 {
			return nil, errors.New("invalid page cursor")
		}
		if r.Before != 0 {
			through = r.Before - 1
		}
		if through > v.Head {
			return nil, errors.New("invalid page cursor")
		}
		return store.PublishedPosts(ctx, h.Thread, through, 20, nil)
	}
	var history []sac.Entry
	switch r.Mode {
	case "recent":
		history, err = store.PublishedPosts(ctx, h.Thread, v.Head, 6, nil)
	case "full":
		if v.Head > 200 {
			return nil, errors.New("full thread exceeds 200 posts; select individual posts instead")
		}
		history, err = store.PublishedPosts(ctx, h.Thread, v.Head, 200, nil)
	case "selected":
		if len(r.Revisions) > 0 {
			history, err = store.PublishedPosts(ctx, h.Thread, v.Head, 200, r.Revisions)
		}
	case "brief":
	default:
		return nil, errors.New("choose which posts to include")
	}
	if err != nil {
		return nil, err
	}
	history = slices.DeleteFunc(history, func(e sac.Entry) bool { return e.Rev == h.Rev })
	if r.Mode == "recent" && len(history) > 5 {
		history = history[1:]
	}
	if len(r.Background) > 4096 {
		return nil, errors.New("keep background within 4096 UTF-8 bytes")
	}
	preview := capsulePreview{Text: target.Format(history, r.Background), Count: len(history)}
	if strings.TrimSpace(r.Background) == "" && !slices.ContainsFunc(history, func(e sac.Entry) bool { return e.Kind == "message" || e.Kind == "decision" || e.Status == "completed" }) {
		preview.Warning = "Will the agent know what the project is? If not, add a sentence about what it does and who it’s for."
	}
	return preview, nil
}

// Derive the author from the published handoff. ProposeResponse atomically
// checks the base, recipient, transition and competing drafts at insertion.
func (s *session) importReply(ctx context.Context, target capsule.Target, r request) (sac.Proposal, error) {
	h := target.Brief
	if r.Text == nil || strings.TrimSpace(*r.Text) == "" {
		return sac.Proposal{}, errors.New("paste the agent’s reply")
	}
	body, status := *r.Text, r.Status
	switch r.Mode {
	case "structured":
		var err error
		status, body, err = target.Parse(body)
		if err != nil {
			return sac.Proposal{}, err
		}
	case "manual":
		if strings.Contains(body, "GhostPlex Reply") {
			return sac.Proposal{}, errors.New("choose GhostPlex Reply v1 to import a formatted response")
		}
	default:
		return sac.Proposal{}, errors.New("choose a reply format")
	}
	store, err := sac.Open(s.project.Space, h.To, false)
	if err != nil {
		return sac.Proposal{}, err
	}
	defer store.Close()
	name := strings.ToUpper(h.To[:1]) + h.To[1:]
	return store.ProposeResponse(ctx, sac.Publish{Kind: "ack", Thread: h.Thread, Base: target.Head, HandoffRev: h.Rev, Status: status, Text: "[Manually relayed from " + name + "] " + body})
}
