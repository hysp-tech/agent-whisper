package project

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ConnectionPlan previews just one client. Never opt into Follow, change an
// existing project role or re-enable an automatic publisher from the window.
func (p Project) ConnectionPlan(name string, access Access) (*SetupPlan, error) {
	if access == LegacyGlobal {
		return p.globalUpgradePlan(name)
	}
	if access != Reader && access != ReviewOnly {
		return nil, errors.New("choose read or review access")
	}
	s, err := p.Discover()
	if err != nil {
		return nil, err
	}
	for i := range s.Choices {
		c := &s.Choices[i]
		c.Selected = c.Name == name
		if !c.Selected {
			continue
		}
		if c.Conflict() {
			return nil, errors.New("existing settings differ; check the GhostPlex entry manually")
		}
		if s.current.Auto(name) || s.current.PicksUp(name) {
			return nil, errors.New("review automatic publishing or queue pickup in ghostplex setup first")
		}
		c.Receive = s.current.ThreadFor(name) != ""
		c.Access = access
	}
	return s.Plan()
}

// TestConnection launches only our own server with an exact recognized
// configuration. Listing tools never counts as an actual MCP call.
func (p Project) TestConnection(ctx context.Context, name string) ([]string, error) {
	if isGlobal(name) {
		if access := p.DashboardGlobal(name); access != Reader && access != ReviewOnly {
			return nil, errors.New("set up this global connection for this project first")
		}
	}
	c, err := setupClient(name)
	if err != nil {
		return nil, err
	}
	_, access, err := p.server(c)
	if err != nil || (access != Reader && access != ReviewOnly && (access != Writer || isGlobal(name))) {
		return nil, errors.New("no matching connection; review the project, executable and permissions")
	}
	return p.checkTools(ctx, c, access)
}

// Record only the modification time of a private, empty marker per label and
// access mode. Chat and Code can use identical arguments: never infer a host
// from a shared label. Diagnostics must not change the outcome of a tool call.
func callMarker(space, agent string, access Access) string {
	switch agent {
	case "claude", "codex", "cursor", "gemini", "muse":
	default:
		return ""
	}
	switch access {
	case Writer:
		return filepath.Join(space, "last-call-"+agent+"-write")
	case ReviewOnly:
		return filepath.Join(space, "last-call-"+agent+"-review")
	}
	return ""
}

func ObserveCalls(space, agent string, access Access) mcp.Middleware {
	path := callMarker(space, agent, access)
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			out, err := next(ctx, method, req)
			if result, ok := out.(*mcp.CallToolResult); path != "" && method == "tools/call" && err == nil && ok && result != nil && !result.IsError {
				_ = replace(path, nil, 0600)
			}
			return out, err
		}
	}
}

func (p Project) LastCall(agent string, access Access) string {
	path := callMarker(p.Space, agent, access)
	if path != "" {
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Size() == 0 {
			return info.ModTime().UTC().Format(time.RFC3339)
		}
	}
	return ""
}
