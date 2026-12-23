//go:build !darwin || !cgo

package desktop

import (
	"errors"

	"github.com/hysp-tech/ghostplex/internal/project"
)

func Run(project.Project, string) error {
	return errors.New("desktop requires macOS with a cgo-enabled build; use 'ghostplex watch' and 'ghostplex review' instead")
}
