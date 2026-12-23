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
	"crypto/rand"
	_ "embed"
	"errors"
	"os"
	"runtime"
	"runtime/cgo"
	"strings"
	"unsafe"

	"github.com/hysp-tech/agent-whisper/internal/project"
	"github.com/hysp-tech/agent-whisper/internal/whisper"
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

//go:embed app.js
var js string

func Run(p project.Project, thread string) error {
	if thread != "" && thread != "." && !whisper.ValidLabel(thread) {
		return errors.New("invalid thread")
	}
	s := &session{project: p, initial: thread}
	defer s.shutdown()
	h := cgo.NewHandle(s)
	defer h.Delete()
	page := strings.NewReplacer("__NONCE__", rand.Text(), "__CSS__", css, "__JS__", js).Replace(html)
	body := C.CString(page)
	defer C.free(unsafe.Pointer(body))
	applyDockIcon()
	C.showDashboard(C.uintptr_t(h), body)
	return nil
}

//export dashboardRequest
func dashboardRequest(h C.uintptr_t, request *C.char) *C.char {
	return C.CString(cgo.Handle(h).Value().(*session).respond(C.GoString(request)))
}
