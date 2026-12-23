package desktop

import (
	"os"
	"path/filepath"
	"strings"
)

// LaunchedAsApp reports whether this process is the macOS bundle executable.
func LaunchedAsApp() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return false
	}
	return strings.Contains(exe, ".app/Contents/MacOS/")
}

func stripLaunchServices(args []string) []string {
	out := args[:0]
	for _, arg := range args {
		if strings.HasPrefix(arg, "-psn_") {
			continue
		}
		out = append(out, arg)
	}
	return out
}

// AppArgs turns a bare Agent Whisper.app launch into `whisper desktop`.
func AppArgs(args []string) []string {
	args = stripLaunchServices(append([]string{}, args...))
	if LaunchedAsApp() && len(args) == 0 {
		return []string{"desktop"}
	}
	return args
}
