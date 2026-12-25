//go:build !darwin || !cgo

package desktop

import "context"

func pythonPath() string { return "" }
func runPython(context.Context, string, string) pythonResult {
	return pythonResult{State: "unavailable"}
}
