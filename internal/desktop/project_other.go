//go:build !darwin || !cgo

package desktop

import "github.com/hysp-tech/agent-whisper/internal/project"

func OpenProject() (project.Project, error) {
	return project.Locate(false)
}

func applyDockIcon() {}
