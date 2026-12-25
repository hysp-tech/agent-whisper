//go:build darwin && cgo

package desktop

/*
#include <libproc.h>
static uint64_t resident(int pid) {
 struct proc_taskinfo info;
 if (proc_pidinfo(pid, PROC_PIDTASKINFO, 0, &info, sizeof(info)) != sizeof(info)) return 0;
 return info.pti_resident_size;
}
*/
import "C"

import (
	"context"
	_ "embed"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Don't invoke the xcrun shim (which may prompt to install tools), search
// PATH or inherit shell startup files. Target the interpreter, not its launcher.
func pythonPath() string {
	// Without the system loader profile, Python can abort before its own
	// startup code runs. Don't probe by launching it in the background.
	for _, file := range []string{"/usr/bin/sandbox-exec", "/System/Library/Sandbox/Profiles/dyld-support.sb"} {
		if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
			return ""
		}
	}
	for _, developer := range []string{"/Library/Developer/CommandLineTools", "/Applications/Xcode.app/Contents/Developer"} {
		root := developer + "/Library/Frameworks/Python3.framework/Versions"
		bin, err := filepath.EvalSymlinks(developer + "/usr/bin/python3")
		if err != nil {
			continue
		}
		version := filepath.Dir(filepath.Dir(bin))
		if filepath.Dir(version) != root {
			continue
		}
		path := version + "/Resources/Python.app/Contents/MacOS/Python"
		if real, err := filepath.EvalSymlinks(path); err == nil && real == path {
			return path
		}
	}
	return ""
}

// Seatbelt, not the Python import filter, is the isolation boundary. No
// fork, network, writes, project, home, third-party packages or other exec.
const pythonSandbox = `(version 1)
(deny default (with no-log))
(import "dyld-support.sb")
(allow process-exec (literal (param "PY")))
(allow file-read* file-map-executable (subpath (param "ROOT")) (subpath "/usr/lib") (subpath "/System/Library"))
(allow file-read* (literal "/dev/urandom") (literal "/dev/random"))`

//go:embed compute.py
var compute string

func runPython(ctx context.Context, path, source string) pythonResult {
	unavailable := pythonResult{State: "unavailable"}
	dir, err := os.MkdirTemp("", "ghostplex-python-*")
	if err != nil {
		return unavailable
	}
	defer os.RemoveAll(dir)
	root := strings.TrimSuffix(path, "/Resources/Python.app/Contents/MacOS/Python")
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", "-D", "PY="+path, "-D", "ROOT="+root, "-p", pythonSandbox, path, "-ISBuX", "utf8", "-c", compute, pythonModules)
	output := capture{limit: (16 << 10) + len("ready\n")}
	cmd.Dir, cmd.Env, cmd.Stdin, cmd.Stdout = dir, []string{}, strings.NewReader(source), &output
	cmd.WaitDelay = time.Second
	cancelGroup(cmd)
	if err := cmd.Start(); err != nil {
		if ctx.Err() == context.Canceled {
			return pythonResult{State: "cancelled"}
		}
		return unavailable
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	// macOS doesn't enforce a portable hard address-space limit. Sample RSS in
	// the parent in addition to the wall clock and CPU limits.
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if C.resident(C.int(cmd.Process.Pid)) > 256<<20 {
				_ = cmd.Process.Kill()
				<-done
				return pythonResult{State: "limit"}
			}
		case err := <-done:
			if ctx.Err() == context.Canceled {
				return pythonResult{State: "cancelled"}
			}
			if ctx.Err() != nil {
				return pythonResult{State: "limit"}
			}
			text, ready := strings.CutPrefix(output.buf.String(), "ready\n")
			if !ready {
				return unavailable
			}
			if err != nil && (cmd.ProcessState.ExitCode() < 0 || cmd.ProcessState.ExitCode() == 124) {
				return pythonResult{State: "limit"}
			}
			if output.truncated {
				// The byte limit may have split the last Unicode character.
				return pythonResult{State: "truncated", Output: strings.ToValidUTF8(text, "")}
			}
			if err != nil {
				return pythonResult{State: "failed", Output: text}
			}
			return pythonResult{State: "completed", Output: text}
		}
	}
}
