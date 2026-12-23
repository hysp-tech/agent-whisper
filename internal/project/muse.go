package project

import "path/filepath"

// The app is a manual recipient, not a global MCP grant. Keep its local
// preference separate from the receipt authorizing Muse Code profile reads.
func (p Project) MuseApp() bool {
	e, err := read(filepath.Join(p.Space, "muse-app"))
	return err == nil && string(e.before) == "enabled"
}

func (p Project) SetMuseApp(enabled bool) error {
	e, err := read(filepath.Join(p.Space, "muse-app"))
	if err != nil {
		return err
	}
	e.after = []byte("disabled")
	if enabled {
		e.after = []byte("enabled")
	}
	return e.apply()
}
