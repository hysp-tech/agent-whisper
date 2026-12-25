//go:build darwin && cgo

package desktop

/*
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#include <stdint.h>
#include <stdlib.h>
void showDashboard(uintptr_t session, const char *html);
*/
import "C"

import (
	"context"
	"crypto/rand"
	_ "embed"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"runtime/cgo"
	"strings"
	"unsafe"

	"github.com/hysp-tech/ghostplex/internal/project"
	"github.com/hysp-tech/ghostplex/internal/sac"
)

// AppKit must run on the startup thread. Leave MCP, hooks and the CLI alone.
func init() {
	if LaunchedAsApp() || (len(os.Args) > 1 && os.Args[1] == "desktop") {
		runtime.LockOSThread()
	}
}

//go:embed index.html
var html string

//go:embed style.css
var css string

//go:embed resources.js
var resourcesJS string

//go:embed workspaces.js
var workspacesJS string

//go:embed app.js
var js string

//go:embed third_party/marked/marked.umd.js
var markedJS string

//go:embed third_party/marked/LICENSE.md
var markedLicense string

//go:embed artifacts.js
var artifactsJS string

//go:embed workspace.js
var workspaceJS string

//go:embed catalog.js
var catalogJS string

//go:embed profiles.js
var profilesJS string

//go:embed gateway.js
var gatewayJS string

//go:embed conversation.js
var conversationJS string

//go:embed environments.js
var environmentsJS string

//go:embed thread-menu.js
var threadMenuJS string

func Run(p project.Project, thread string) error {
	// Finder typically supplies only system paths. Include common user and
	// Homebrew installs for CLI discovery and their interpreter shims.
	if LaunchedAsApp() {
		paths := []string{os.Getenv("PATH"), "/opt/homebrew/bin", "/usr/local/bin"}
		if home, err := os.UserHomeDir(); err == nil {
			paths = append(paths, filepath.Join(home, ".local", "bin"))
		}
		os.Setenv("PATH", strings.Join(paths, ":"))
	}
	if thread != "" && thread != "." && !sac.ValidLabel(thread) {
		return errors.New("invalid thread")
	}
	s := &session{project: p, initial: thread}
	if err := s.startRegistry(context.Background()); err != nil {
		return err
	}
	defer s.registry.Close()
	defer s.shutdown()
	h := cgo.NewHandle(s)
	defer h.Delete()
	page := strings.NewReplacer(
		"__NONCE__", rand.Text(), "__CSS__", css,
		"__MARKED__", "/*!\n"+markedLicense+"*/\n"+markedJS,
		"__JS__", artifactsJS+"\n"+workspaceJS+"\n"+catalogJS+"\n"+profilesJS+"\n"+gatewayJS+"\n"+resourcesJS+"\n"+conversationJS+"\n"+threadMenuJS+"\n"+environmentsJS+"\n"+workspacesJS+"\n"+js,
	).Replace(html)
	body := C.CString(page)
	defer C.free(unsafe.Pointer(body))
	applyDockIcon()
	C.showDashboard(C.uintptr_t(h), body)
	return nil
}

// Called only by the native menu on the serial dashboard queue, never by chat.
//
//export dashboardDebug
func dashboardDebug(h C.uintptr_t, enabled C.int) {
	cgo.Handle(h).Value().(*session).setChatDebug(enabled != 0)
}

//export dashboardRequest
func dashboardRequest(h C.uintptr_t, request *C.char) *C.char {
	return C.CString(cgo.Handle(h).Value().(*session).respond(C.GoString(request)))
}

//export dashboardFolder
func dashboardFolder(h C.uintptr_t, path *C.char) *C.char {
	s := cgo.Handle(h).Value().(*session)
	s.pickedFolder, s.folderToken = C.GoString(path), rand.Text()
	return C.CString(s.folderToken)
}
