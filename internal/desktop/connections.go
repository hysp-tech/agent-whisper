package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/hysp-tech/agent-whisper/internal/project"
)

// Only the preview crosses the bridge, never other profile contents. The
// web view supplies neither a path nor an executable, even at confirmation.
type connectionPreview struct {
	Token, Preview string
	Confirmation   string
	plan           *project.SetupPlan
	expires        time.Time
}

func (s *session) previewConnection(name, mode string) (*connectionPreview, error) {
	s.connection = nil
	access := project.Reader
	switch mode {
	case "read":
	case "review":
		access = project.ReviewOnly
	default:
		return nil, errors.New("choose read or review access")
	}
	plan, err := s.project.ConnectionPlan(name, access)
	if err != nil {
		return nil, err
	}
	s.connection = &connectionPreview{
		Token: rand.Text(), Preview: plan.Preview,
		plan: plan, expires: time.Now().Add(5 * time.Minute),
	}
	// Only a new or expanded global grant needs a typed confirmation.
	if name == "desktop" && plan.PreviousChatAccess != access && plan.PreviousChatAccess != project.ReviewOnly {
		s.connection.Confirmation = plan.Confirmation
	}
	return s.connection, nil
}

func (s *session) applyConnection(ctx context.Context, token, code string) (string, error) {
	preview := s.connection
	s.connection = nil
	if preview == nil || token != preview.Token || code != preview.Confirmation || time.Now().After(preview.expires) {
		return "", errors.New("review the connection again before applying")
	}
	report, err := preview.plan.Apply(ctx)
	if err != nil {
		return "", errors.New("Check settings before retrying. " + err.Error() + "\n" + report)
	}
	return report, nil
}
