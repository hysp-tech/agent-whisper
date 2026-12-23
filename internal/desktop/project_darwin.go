//go:build darwin && cgo

package desktop

/*
#cgo LDFLAGS: -framework Cocoa
#include <stdlib.h>
char *chooseProjectFolder(void);
void setDockIcon(const void *bytes, int length);
void showAppAlert(const char *message);
*/
import "C"

import (
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"github.com/hysp-tech/ghostplex/internal/project"
)

func lastProjectFile() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "Library", "Application Support", "GhostPlex")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(dir, "last-project"), nil
}

func rememberProject(root string) {
	path, err := lastProjectFile()
	if err != nil {
		return
	}
	_ = os.WriteFile(path, []byte(root+"\n"), 0o600)
}

func recalledProject() string {
	path, err := lastProjectFile()
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		data, err = os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(path)), "Agent Whisper", "last-project"))
	}
	if err != nil {
		return ""
	}
	return string(bytesTrimSpace(data))
}

func bytesTrimSpace(data []byte) []byte {
	start, end := 0, len(data)
	for start < end && (data[start] == ' ' || data[start] == '\n' || data[start] == '\r' || data[start] == '\t') {
		start++
	}
	for end > start && (data[end-1] == ' ' || data[end-1] == '\n' || data[end-1] == '\r' || data[end-1] == '\t') {
		end--
	}
	return data[start:end]
}

func locateOrOpen() (project.Project, error) {
	if p, err := project.Locate(false); err == nil {
		rememberProject(p.Root)
		return p, nil
	}
	if !LaunchedAsApp() {
		return project.Locate(false)
	}
	if last := recalledProject(); last != "" {
		if err := os.Chdir(last); err == nil {
			if p, err := project.Locate(false); err == nil {
				rememberProject(p.Root)
				return p, nil
			}
		}
	}
	chosen := C.chooseProjectFolder()
	if chosen == nil {
		return project.Project{}, errors.New("no project folder chosen")
	}
	defer C.free(unsafe.Pointer(chosen))
	if err := os.Chdir(C.GoString(chosen)); err != nil {
		return project.Project{}, err
	}
	p, err := project.Locate(false)
	if err != nil {
		msg := C.CString("No GhostPlex project found in that folder. Run ghostplex init at the project root first.")
		C.showAppAlert(msg)
		C.free(unsafe.Pointer(msg))
		return project.Project{}, err
	}
	rememberProject(p.Root)
	return p, nil
}

// OpenProject finds the current GhostPlex project. A bare app launch can reopen
// the last folder or ask for one.
func OpenProject() (project.Project, error) {
	return locateOrOpen()
}

func applyDockIcon() {
	if len(dockIconPNG) == 0 {
		return
	}
	C.setDockIcon(unsafe.Pointer(&dockIconPNG[0]), C.int(len(dockIconPNG)))
}
