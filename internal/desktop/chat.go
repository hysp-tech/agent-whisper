package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/hysp-tech/agent-whisper/internal/project"
)

// Only the preview and confirmation cross the bridge, never profile contents.
type chatPreview struct {
	Token, Preview, Confirmation string
	Previous, Access             project.Access
	plan                         *project.SetupPlan
	expires                      time.Time
}

func (s *session) previewChat(mode string) (*chatPreview, error) {
	s.chat = nil
	access := project.Reader
	switch mode {
	case "read":
	case "review":
		access = project.ReviewOnly
	default:
		return nil, errors.New("choose read or review access for Claude Desktop Chat")
	}
	plan, err := s.project.ChatPlan(access)
	if err != nil {
		return nil, err
	}
	s.chat = &chatPreview{
		Token: rand.Text(), Preview: plan.Preview, Confirmation: plan.Confirmation,
		Previous: plan.PreviousChatAccess, Access: access,
		plan: plan, expires: time.Now().Add(5 * time.Minute),
	}
	return s.chat, nil
}

func (s *session) applyChat(ctx context.Context, r request) (string, error) {
	preview := s.chat
	s.chat = nil
	if preview == nil || r.Token != preview.Token || r.Code != preview.Confirmation || time.Now().After(preview.expires) {
		return "", errors.New("review the Chat connection again before applying")
	}
	report, err := preview.plan.Apply(ctx)
	if err != nil {
		return "", errors.New("Check Claude Desktop settings before retrying. " + err.Error() + "\n" + report)
	}
	return report, nil
}
