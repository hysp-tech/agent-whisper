package desktop

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// Deliberately separate from registry: no IDs, permissions, discovery
// history, vault references or values can round-trip through a template.
type environmentDocument struct {
	Format  string
	Name    string
	Servers []serverConfig
}

const templateFormat = "ghostplex.environment.v1"
const templateLimit = 512 << 10

func (s *session) exampleServer() serverConfig {
	return serverConfig{Name: "GhostPlex · read only", Transport: "stdio", Target: s.project.Binary, Args: []string{"-space", s.project.Space, "-agent", "discovery", "-read-only"}}
}
func (s *session) environmentTemplates() []environmentDocument {
	return []environmentDocument{
		{templateFormat, "Project context", []serverConfig{s.exampleServer()}},
		{templateFormat, "Remote tools", []serverConfig{{Name: "HTTPS server", Transport: "https", Target: "https://example.invalid/mcp", Keys: []string{"Bearer"}}}},
		{templateFormat, "Local development", []serverConfig{{Name: "Local server", Transport: "stdio", Target: "/absolute/path/to/server", Args: []string{"--stdio"}, Keys: []string{"SERVICE_TOKEN"}}}},
	}
}
func parseEnvironment(text *string) (environmentDocument, error) {
	var doc environmentDocument
	if text == nil || len(*text) > templateLimit {
		return doc, errors.New("Paste a GhostPlex environment JSON document up to 512 KiB.")
	}
	d := json.NewDecoder(strings.NewReader(*text))
	d.DisallowUnknownFields()
	if d.Decode(&doc) != nil || d.Decode(new(any)) != io.EOF || doc.Format != templateFormat || !validSettingName(doc.Name) || doc.Servers == nil || len(doc.Servers) > 32 {
		return doc, errors.New("Expected ghostplex.environment.v1 with a name and up to 32 servers. Do not include values, permissions or other fields.")
	}
	for i, c := range doc.Servers {
		if err := c.validate(); err != nil {
			return doc, fmt.Errorf("Server %d: %w", i+1, err)
		}
		if slices.ContainsFunc(doc.Servers[:i], func(prev serverConfig) bool { return strings.EqualFold(prev.Name, c.Name) }) {
			return doc, errors.New("Server names must be unique.")
		}
	}
	return doc, nil
}
func (s *session) templateRequest(ctx context.Context, r request) (any, error) {
	if r.Action == "environmentTemplates" {
		return s.environmentTemplates(), nil
	}
	if r.Action == "previewEnvironment" {
		return parseEnvironment(r.Text)
	}
	db, v, err := openRegistry(ctx, s.project.Space)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if v.Version != r.Base {
		return nil, errStaleRegistry
	}
	if r.Action == "exportEnvironment" {
		for _, env := range v.Environments {
			if env.ID != r.EnvironmentEdit.Environment {
				continue
			}
			doc := environmentDocument{templateFormat, env.Name, []serverConfig{}}
			for _, srv := range env.Servers {
				doc.Servers = append(doc.Servers, srv.serverConfig)
			}
			raw, err := json.MarshalIndent(doc, "", "  ")
			if err != nil || len(raw) > templateLimit {
				return nil, errors.New("This environment exceeds the 512 KiB export limit.")
			}
			return string(raw), nil
		}
		return nil, errStaleRegistry
	}
	doc, err := parseEnvironment(r.Text)
	if err != nil {
		return nil, err
	}
	if len(v.Environments) >= 32 {
		return nil, errors.New("This project already has 32 environments.")
	}
	if slices.ContainsFunc(v.Environments, func(e toolEnvironment) bool { return strings.EqualFold(e.Name, doc.Name) }) {
		return nil, errors.New("Choose a unique name for the new environment.")
	}
	env := toolEnvironment{ID: rand.Text(), Name: doc.Name}
	for _, c := range doc.Servers {
		env.Servers = append(env.Servers, registeredServer{ID: rand.Text(), serverConfig: c, NeedsValues: len(c.Keys) > 0})
	}
	v.Environments = append(v.Environments, env)
	if err := v.commit(ctx, db); err != nil {
		return nil, err
	}
	return v.environmentView, nil
}
