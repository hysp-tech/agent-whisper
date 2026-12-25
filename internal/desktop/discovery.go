package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A successful test creates a new grant namespace. Keep only simple input
// names and types, never raw schemas, descriptions or server instructions.
type discoveryResult struct {
	Ticket string                       `json:",omitempty"`
	Inputs map[string]map[string]string `json:",omitempty"`
	At     string
	Tools  []string
	Error  string
}
type discoveryJob struct {
	global        bool
	token, server string
	version       int64
	cancel        context.CancelFunc
	done          chan discoveryResult
}

var errExpiredTest = errors.New("Test expired. Reopen the environment and try again.")

const discoveryTimeout = 12 * time.Second

func (s *session) startDiscovery(server registeredServer, ref string, version int64) (string, error) {
	if !server.Enabled {
		return "", errors.New("Enable this server before testing.")
	}
	if err := server.validate(); err != nil {
		return "", err
	}
	if j := s.discovery; j != nil {
		select {
		case <-j.done:
			s.discovery = nil
		default:
			return "", errors.New("Another test is still running. Try again shortly.")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), discoveryTimeout)
	j := &discoveryJob{server.global, rand.Text(), server.ID, version, cancel, make(chan discoveryResult, 1)}
	s.discovery = j
	go func() {
		defer cancel()
		values, err := s.serverValues(server, ref)
		var result discoveryResult
		if err != nil {
			result.Error = errKeychain.Error()
		} else if ctx.Err() == nil {
			result = discoverTools(ctx, server, values, http.DefaultTransport)
		}
		if ctx.Err() != nil {
			result = discoveryResult{Error: "Test timed out. Check server startup and network access."}
		}
		result.At = time.Now().UTC().Format(time.RFC3339)
		j.done <- result
	}()
	return j.token, nil
}
func (s *session) cancelDiscovery(token string) error {
	if s.discovery == nil || s.discovery.token != token {
		return errExpiredTest
	}
	s.discovery.cancel()
	s.discovery.token = ""
	return nil
}
func (s *session) readDiscovery(token, id string, version int64, global bool) (*discoveryResult, error) {
	j := s.discovery
	if j == nil || token == "" || j.token != token || j.global != global || j.server != id || j.version != version {
		return nil, errExpiredTest
	}
	select {
	case result := <-j.done:
		s.discovery = nil
		return &result, nil
	default:
		return nil, nil
	}
}

type discoveryHTTP struct {
	base   http.RoundTripper
	bearer string
}

func (t discoveryHTTP) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.bearer != "" {
		req = req.Clone(req.Context())
		req.Header.Set("Authorization", "Bearer "+t.bearer)
	}
	resp, err := t.base.RoundTrip(req)
	if err == nil {
		resp.Body = struct {
			io.Reader
			io.Closer
		}{io.LimitReader(resp.Body, 4<<20), resp.Body}
	}
	return resp, err
}

var advertisedName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,128}$`)

func discoverTools(ctx context.Context, server registeredServer, values map[string]string, base http.RoundTripper) discoveryResult {
	var result discoveryResult
	err := withMCP(ctx, server, values, base, func(conn *mcp.ClientSession) error {
		result = listTools(ctx, conn, values)
		return nil
	})
	if err != nil {
		return discoveryResult{Error: err.Error()}
	}
	return result
}

func withMCP(ctx context.Context, server registeredServer, values map[string]string, base http.RoundTripper, use func(*mcp.ClientSession) error) error {
	var transport mcp.Transport
	if server.Transport == "stdio" {
		dir, err := os.MkdirTemp("", "ghostplex-mcp-*")
		if err != nil {
			return errors.New("Cannot create a temporary working directory.")
		}
		defer os.RemoveAll(dir)
		cmd := exec.CommandContext(ctx, server.Target, server.Args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=/usr/bin:/bin:/opt/homebrew/bin:/usr/local/bin", "HOME=" + dir, "TMPDIR=" + dir}
		for _, k := range server.Keys {
			cmd.Env = append(cmd.Env, k+"="+values[k])
		}
		cancelGroup(cmd)
		transport = &mcp.CommandTransport{Command: cmd, TerminateDuration: 300 * time.Millisecond}
	} else {
		client := &http.Client{Transport: discoveryHTTP{base, values["Bearer"]}, Timeout: discoveryTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		transport = &mcp.StreamableClientTransport{Endpoint: server.Target, HTTPClient: client, MaxRetries: -1, DisableStandaloneSSE: true}
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "ghostplex-desktop", Version: "1"}, &mcp.ClientOptions{Capabilities: &mcp.ClientCapabilities{}, Logger: slog.New(slog.DiscardHandler)})
	conn, err := client.Connect(ctx, transport, nil)
	if err != nil {
		if server.Transport == "stdio" {
			return errors.New("Could not start MCP. Check executable permissions, arguments and variables.")
		}
		return errors.New("Could not initialize MCP. Check the HTTPS endpoint, certificate and bearer token. Redirects are not followed.")
	}
	defer conn.Close()
	return use(conn)
}

func matchesValue(text string, values map[string]string) bool {
	for _, value := range values {
		if value != "" && strings.Contains(text, value) {
			return true
		}
	}
	return false
}

func inputHints(tool *mcp.Tool, values map[string]string) (map[string]string, bool) {
	schema, ok := tool.InputSchema.(map[string]any)
	if !ok {
		return nil, false
	}
	props, _ := schema["properties"].(map[string]any)
	if len(props) > 32 {
		return nil, false
	}
	required, _ := schema["required"].([]any)
	hints := map[string]string{}
	for name, prop := range props {
		if !advertisedName.MatchString(name) || matchesValue(name, values) {
			return nil, false
		}
		field, _ := prop.(map[string]any)
		kind, _ := field["type"].(string)
		switch kind {
		case "string", "boolean", "integer", "number", "array", "object":
		default:
			kind = "any"
		}
		if slices.Contains(required, any(name)) {
			kind += " (required)"
		}
		hints[name] = kind
	}
	return hints, true
}

func listTools(ctx context.Context, conn *mcp.ClientSession, values map[string]string) discoveryResult {
	inputs := map[string]map[string]string{}
	caps := conn.InitializeResult().Capabilities
	if caps == nil || caps.Tools == nil {
		return discoveryResult{}
	}
	var names []string
	var cursor string
	for range 16 {
		list, err := conn.ListTools(ctx, &mcp.ListToolsParams{Cursor: cursor})
		if err != nil || list == nil {
			return discoveryResult{Error: "Connected, but tools/list failed. Check server permissions."}
		}
		for _, tool := range list.Tools {
			if tool == nil || !advertisedName.MatchString(tool.Name) || slices.Contains(names, tool.Name) {
				return discoveryResult{Error: "Server returned an invalid or duplicate tool name."}
			}
			if matchesValue(tool.Name, values) {
				return discoveryResult{Error: "A tool name matched a private value. Results withheld."}
			}
			if hints, ok := inputHints(tool, values); ok {
				inputs[tool.Name] = hints
			}
			names = append(names, tool.Name)
			if len(names) > 512 {
				return discoveryResult{Error: "Server advertised more than 512 tools."}
			}
		}
		cursor = list.NextCursor
		if cursor == "" {
			slices.Sort(names)
			return discoveryResult{Tools: names, Ticket: rand.Text(), Inputs: inputs}
		}
	}
	return discoveryResult{Error: "Server exceeded 16 pages of tools."}
}
