//go:build !darwin && !linux

package desktop

import (
	"os"
	"os/exec"
)

func claim(string) (*os.File, error) { return nil, os.ErrInvalid }
func cancelGroup(*exec.Cmd)          {}
