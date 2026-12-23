//go:build !darwin || !cgo

package desktop

import (
	"errors"

	"github.com/hysp-tech/agent-whisper/internal/project"
)

func Run(project.Project, string) error {
	return errors.New("desktop requires macOS with a cgo-enabled build; use 'whisper watch' and 'whisper review' instead")
}
