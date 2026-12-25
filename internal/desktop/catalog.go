package desktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The only catalog data allowed across the bridge. In particular, never return
// Claude's account/commands or Codex's instructions. Nil capabilities mean
// unknown, not unsupported; an empty Efforts list means CLI default only.
type modelChoice struct {
	ID, Label string
	Efforts   []string
	Verbosity *bool
}

type catalogJob struct {
	id     string
	cancel context.CancelFunc
	done   chan []modelChoice
}

func (s *session) cancelCatalog() {
	if s.catalog != nil {
		s.catalog.cancel()
		s.catalog = nil
	}
}

// A model listing can wait for the network. Keep the serial desktop bridge
// responsive to Stop, navigation and shutdown while it runs.
func (s *session) catalogRequest(r request) (any, error) {
	if r.Action == "startCatalog" {
		if _, ok := chatHarnesses[r.Client]; !ok || r.Token == "" || chatExecutable(s.project.Root, r.Client) != r.Token {
			return nil, errors.New("CLI missing or changed. Reopen Profiles or enter a model ID manually.")
		}
		s.cancelCatalog()
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		j := &catalogJob{rand.Text(), cancel, make(chan []modelChoice, 1)}
		s.catalog = j
		// Cancellation can outlive the current workspace. Keep the original root.
		worker := session{project: s.project}
		go func() {
			defer cancel()
			j.done <- worker.discoverModels(ctx, r.Client, r.Token)
		}()
		return j.id, nil
	}
	if s.catalog == nil || s.catalog.id != r.Token {
		return nil, errors.New("Model lookup expired. Refresh to try again.")
	}
	if r.Action == "cancelCatalog" {
		s.cancelCatalog()
		return nil, nil
	}
	select {
	case models := <-s.catalog.done:
		s.cancelCatalog()
		if len(models) == 0 {
			return nil, errors.New("Couldn’t list models. Check the CLI version and sign-in, or enter a model ID manually.")
		}
		return models, nil
	default:
		return nil, nil
	}
}

const claudeInitialize = `{"type":"control_request","request_id":"catalog","request":{"subtype":"initialize"}}` + "\n"

func (s *session) discoverModels(ctx context.Context, name, path string) []modelChoice {
	var args []string
	switch name {
	case "codex":
		// Private chat runs with --ignore-user-config. Plain debug models
		// can list aliases from a provider that chat will never load.
		args = []string{"debug", "models", "--bundled"}
	case "claude":
		// Initialize the stream protocol, then EOF. Never submit a user turn.
		args = append(claudeArgs("", "stream-json"), "--input-format", "stream-json", "--verbose")
	case "cursor":
		args = []string{"--disable-auto-update", "--disable-project-configs", "--disable-indexing", "--list-models"}
	default:
		return nil
	}
	dir, err := os.MkdirTemp("", "ghostplex-models-*")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(dir)
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir
	if name == "claude" {
		cmd.Stdin = strings.NewReader(claudeInitialize)
	}
	if name == "cursor" && s.prepareCursor(cmd) != nil {
		return nil
	}
	cmd.Env = append(cmd.Environ(), "NO_COLOR=1")
	cmd.WaitDelay = time.Second
	cancelGroup(cmd)
	// Catalogs may contain large model prompts. Bound the entire response and
	// discard stderr instead of exposing raw CLI errors or partial listings.
	out := capture{limit: 4 << 20}
	cmd.Stdout = &out
	if cmd.Run() != nil || ctx.Err() != nil || out.truncated || !utf8.Valid(out.buf.Bytes()) {
		return nil
	}
	return parseModels(name, out.buf.Bytes())
}

var cursorVariant = regexp.MustCompile(`-(minimal|low|medium|high|xhigh|max)(-fast)?$`)
var ansiColor = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func parseModels(name string, data []byte) []modelChoice {
	var models []modelChoice
	seen := map[string]bool{}
	add := func(id, label string, levels []string, detail *bool) {
		if seen[id] || len(models) >= 512 || !validModelID(name, id) {
			return
		}
		seen[id] = true
		if label == "" || len(label) > 180 || strings.IndexFunc(label, unicode.IsControl) >= 0 {
			label = id
		}
		var efforts []string
		if levels != nil {
			efforts = []string{}
			for _, effort := range chatHarnesses[name].Efforts {
				if slices.Contains(levels, effort) {
					efforts = append(efforts, effort)
				}
			}
		}
		models = append(models, modelChoice{id, label, efforts, detail})
	}
	switch name {
	case "codex":
		var catalog struct {
			Models []struct {
				Slug, Visibility string
				Label            string                    `json:"display_name"`
				Levels           []struct{ Effort string } `json:"supported_reasoning_levels"`
				Detail           *bool                     `json:"support_verbosity"`
			}
		}
		if json.Unmarshal(data, &catalog) != nil {
			return nil
		}
		for _, m := range catalog.Models {
			if m.Visibility != "" && m.Visibility != "list" {
				continue
			}
			var levels []string
			if m.Levels != nil {
				levels = make([]string, len(m.Levels))
				for i, l := range m.Levels {
					levels[i] = l.Effort
				}
			}
			add(m.Slug, m.Label, levels, m.Detail)
		}
	case "claude":
		for line := range bytes.Lines(data) {
			var event struct {
				Type     string
				Response struct {
					Subtype  string
					ID       string `json:"request_id"`
					Response struct {
						Models []struct {
							Value, DisplayName    string
							SupportsEffort        bool
							SupportedEffortLevels []string
						}
					}
				}
			}
			if json.Unmarshal(line, &event) != nil || event.Type != "control_response" || event.Response.ID != "catalog" || event.Response.Subtype != "success" {
				continue
			}
			for _, m := range event.Response.Response.Models {
				if m.Value == "default" {
					continue
				} // picker has an explicit CLI default row
				if !m.SupportsEffort && m.SupportedEffortLevels == nil {
					m.SupportedEffortLevels = []string{}
				}
				add(m.Value, m.DisplayName, m.SupportedEffortLevels, nil)
			}
		}
	case "cursor":
		for line := range bytes.Lines(data) {
			id, label, ok := strings.Cut(strings.TrimSpace(ansiColor.ReplaceAllString(string(line), "")), " - ")
			if !ok || label == "" {
				continue
			}
			var levels []string
			if id == "auto" || cursorVariant.MatchString(id) {
				levels = []string{}
			}
			add(id, strings.TrimRight(label, "\u200b"), levels, nil)
		}
	}
	return models
}
