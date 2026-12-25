package desktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/hysp-tech/ghostplex/internal/localdb"
)

// Only the registry view crosses back to WebKit. Keychain references are
// generated here, never accepted on input, and never included in snapshots.
type environmentView struct {
	Overrides    map[string]string `json:",omitempty"` // Global server ID → off or project-specific selection epoch.
	Version      int64
	Environments []toolEnvironment
	Warning      string `json:",omitempty"`
}
type toolEnvironment struct {
	ID, Name string
	Servers  []registeredServer
}
type serverConfig struct {
	Name, Transport, Target string
	Args, Keys              []string
}
type registeredServer struct {
	serverConfig
	global      bool // attached only by the registry reader, never accepted from the bridge
	OAuth       bool `json:",omitempty"`
	ID          string
	Enabled     bool
	NeedsValues bool `json:",omitempty"`
	Last        *discoveryResult
}
type registry struct {
	environmentView
	Refs map[string]string
}
type environmentEdit struct {
	Environment, Server, Name string
	Config                    serverConfig
	Values                    map[string]string
}

var errStaleRegistry = errors.New("MCP servers changed. Reopen the manager and try again.")
var errRegistry = errors.New("Cannot read the local environment registry.")
var envKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
var bearerValue = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

func plainSetting(v string, limit int) bool {
	return len(v) <= limit && strings.IndexFunc(v, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}
func validSettingName(v string) bool {
	return v != "" && v == strings.TrimSpace(v) && plainSetting(v, 64)
}

func (c serverConfig) validate() error {
	if !validSettingName(c.Name) {
		return errors.New("Enter a server name (up to 64 bytes).")
	}
	if !plainSetting(c.Target, 2048) || c.Target != strings.TrimSpace(c.Target) {
		return errors.New("Check the server address or executable path.")
	}
	switch c.Transport {
	case "stdio":
		if !filepath.IsAbs(c.Target) || len(c.Args) > 64 {
			return errors.New("Use an absolute executable path and up to 64 arguments.")
		}
		for _, arg := range c.Args {
			if arg == "" || !plainSetting(arg, 2048) {
				return errors.New("Use one nonempty argument per line (up to 2048 bytes).")
			}
		}
		if len(c.Keys) > 32 {
			return errors.New("Use at most 32 variables.")
		}
		for i, k := range c.Keys {
			if !envKey.MatchString(k) || slices.Contains(c.Keys[:i], k) || k == "PATH" || k == "HOME" || k == "TMPDIR" {
				return errors.New("Use unique variable names with letters, digits and underscores. Start with a letter or underscore. PATH, HOME and TMPDIR are reserved.")
			}
		}
	case "https":
		u, err := url.Parse(c.Target)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(c.Target, "?# ") || len(c.Args) != 0 || (len(c.Keys) > 0 && !slices.Equal(c.Keys, []string{"Bearer"})) {
			return errors.New("Use a Streamable HTTP endpoint with https:// and no credentials, query or fragment.")
		}
	default:
		return errors.New("Choose a supported MCP transport.")
	}
	return nil
}

func openRegistry(ctx context.Context, space string) (*sql.DB, registry, error) {
	db, err := localdb.Open(space, "environments.sqlite", false)
	if err != nil {
		return nil, registry{}, errRegistry
	}
	var v registry
	var data []byte
	if _, err = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS registry (id INTEGER PRIMARY KEY CHECK(id=1), version INTEGER NOT NULL, data BLOB NOT NULL)`); err == nil {
		err = db.QueryRowContext(ctx, `SELECT data FROM registry WHERE id=1`).Scan(&data)
		if errors.Is(err, sql.ErrNoRows) {
			v.Environments = []toolEnvironment{{ID: "default", Name: "Default"}}
			v.Refs = make(map[string]string)
			return db, v, nil
		}
	}
	if err != nil || json.Unmarshal(data, &v) != nil || len(v.Environments) == 0 || v.Refs == nil {
		db.Close()
		return nil, registry{}, errRegistry
	}
	return db, v, nil
}

func (v *registry) commit(ctx context.Context, db *sql.DB) error {
	v.Version++
	data, err := json.Marshal(v)
	if err != nil {
		return errRegistry
	}
	res, err := db.ExecContext(ctx, `INSERT INTO registry VALUES (1,?,?) ON CONFLICT(id) DO UPDATE SET version=excluded.version,data=excluded.data WHERE registry.version=excluded.version-1`, v.Version, data)
	if err != nil {
		return errors.New("Could not save MCP servers.")
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errStaleRegistry
	}
	return nil
}

// Each replacement gets a new account. Bind it to this project, server and
// exact destination, so editing the registry cannot redirect a stored value.
func secretAccount(space string, srv registeredServer, ref string) string {
	data, _ := json.Marshal([]any{space, srv.ID, srv.Transport, srv.Target, srv.Args, srv.Keys, ref})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

type environmentVault interface {
	put(string, string) error
	get(string) (string, error)
	remove(string) error
}

func (s *session) vault() environmentVault {
	if s.envVault != nil {
		return s.envVault
	}
	return keychainVault{}
}
func (s *session) serverValues(srv registeredServer, ref string) (map[string]string, error) {
	values := make(map[string]string)
	if len(srv.Keys) == 0 {
		return values, nil
	}
	data, err := s.vault().get(secretAccount(s.registrySpace(srv.global), srv, ref))
	if err == nil && json.Unmarshal([]byte(data), &values) == nil && len(values) == len(srv.Keys) {
		for _, k := range srv.Keys {
			if values[k] == "" {
				return nil, errKeychain
			}
		}
		return values, nil
	}
	return nil, errKeychain
}

type keychainStatus int

func (k keychainStatus) Error() string {
	switch k {
	case -25300:
		return "item not found"
	case -25308:
		return "interaction not allowed"
	case -25293:
		return "authorization failed"
	case -128:
		return "access canceled"
	default:
		return fmt.Sprintf("read failed (OSStatus %d)", k)
	}
}
func (k keychainStatus) Unwrap() error { return errKeychain }

var errKeychain = errors.New("Cannot access saved values. Check macOS Keychain or re-enter the values.")

func (s *session) replaceValues(v *registry, old, next registeredServer, input map[string]string) (string, error) {
	same := !old.NeedsValues && old.Transport == next.Transport && old.Target == next.Target && slices.Equal(old.Args, next.Args)
	if len(input) == 0 && same && slices.Equal(old.Keys, next.Keys) {
		return "", nil
	}
	for k, x := range input {
		if !slices.Contains(next.Keys, k) || x == "" || !plainSetting(x, 8192) || next.Transport == "https" && !bearerValue.MatchString(x) {
			return "", errors.New("Check the variable values or bearer token (up to 8192 bytes each).")
		}
	}
	values := map[string]string{}
	var saved map[string]string
	for _, k := range next.Keys {
		if x := input[k]; x != "" {
			values[k] = x
			continue
		}
		if !same || !slices.Contains(old.Keys, k) {
			return "", errors.New("Enter a value for every new variable and re-enter all values when changing the destination or arguments.")
		}
		if saved == nil {
			var err error
			saved, err = s.serverValues(old, v.Refs[old.ID])
			if err != nil {
				return "", err
			}
		}
		values[k] = saved[k]
	}
	delete(v.Refs, next.ID)
	if len(values) == 0 {
		return "", nil
	}
	ref := rand.Text()
	account := secretAccount(s.registrySpace(next.global), next, ref)
	data, _ := json.Marshal(values)
	if s.vault().put(account, string(data)) != nil {
		return "", errKeychain
	}
	v.Refs[next.ID] = ref
	return account, nil
}

func (s *session) environmentRequest(ctx context.Context, r request) (any, error) {
	if r.Action == "cancelDiscovery" {
		return nil, s.cancelDiscovery(r.Token)
	}
	if r.Action == "cancelSignIn" {
		return nil, s.cancelSignIn(r.Token)
	}
	space := s.registrySpace(r.Global)
	db, v, err := openRegistry(ctx, space)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if r.Action == "environments" {
		return v.environmentView, nil
	}
	if v.Version != r.Base {
		return nil, errStaleRegistry
	}
	edit := r.EnvironmentEdit
	if r.Action == "projectServer" {
		if r.Global {
			return nil, errStaleRegistry
		}
		global, catalog, err := openRegistry(ctx, s.registrySpace(true))
		if err != nil {
			return nil, err
		}
		global.Close()
		if !slices.ContainsFunc(catalog.Environments, func(e toolEnvironment) bool {
			return slices.ContainsFunc(e.Servers, func(server registeredServer) bool { return server.ID == edit.Server })
		}) {
			return nil, errStaleRegistry
		}
		if v.Overrides == nil {
			v.Overrides = map[string]string{}
		}
		// Re-enabling a server must never restore old thread grants or pending calls.
		v.Overrides[edit.Server] = "off"
		if r.Enabled {
			v.Overrides[edit.Server] = rand.Text()
		}
		if err := v.commit(ctx, db); err != nil {
			return nil, err
		}
		return v.environmentView, nil
	}
	ei := slices.IndexFunc(v.Environments, func(e toolEnvironment) bool { return e.ID == edit.Environment })
	if ei < 0 && !(r.Action == "saveEnvironment" && edit.Environment == "") {
		return nil, errStaleRegistry
	}
	var obsolete []string
	var created string
	forget := func(server registeredServer) {
		if ref := v.Refs[server.ID]; ref != "" {
			obsolete = append(obsolete, secretAccount(space, server, ref))
			delete(v.Refs, server.ID)
		}
	}
	switch r.Action {
	case "saveEnvironment":
		if !validSettingName(edit.Name) || slices.ContainsFunc(v.Environments, func(e toolEnvironment) bool { return e.ID != edit.Environment && strings.EqualFold(e.Name, edit.Name) }) {
			return nil, errors.New("Choose a unique environment name (up to 64 bytes).")
		}
		if ei < 0 {
			if len(v.Environments) >= 32 {
				return nil, errors.New("This project already has 32 environments.")
			}
			v.Environments = append(v.Environments, toolEnvironment{ID: rand.Text(), Name: edit.Name})
		} else {
			v.Environments[ei].Name = edit.Name
		}
	case "deleteEnvironment":
		if len(v.Environments) == 1 {
			return nil, errors.New("Keep at least one environment.")
		}
		for _, server := range v.Environments[ei].Servers {
			forget(server)
		}
		v.Environments = slices.Delete(v.Environments, ei, ei+1)
	default:
		env := &v.Environments[ei]
		i := slices.IndexFunc(env.Servers, func(t registeredServer) bool { return t.ID == edit.Server })
		var old registeredServer
		if i >= 0 {
			old = env.Servers[i]
			old.global = r.Global
		} else if r.Action != "saveServer" || edit.Server != "" {
			return nil, errStaleRegistry
		}
		switch r.Action {
		case "startSignIn":
			return s.startSignIn(old, v.Version)
		case "signOut":
			if !old.OAuth {
				return nil, errStaleRegistry
			}
			forget(old)
			old.Keys = nil
			old.Last = nil
			old.OAuth = false
			old.Enabled = false
			env.Servers[i] = old
		case "saveServer", "readSignIn":
			if r.Action == "readSignIn" {
				value, err := s.readSignIn(r.Token, old, v.Version)
				if err != nil || value == "" {
					return nil, err
				}
				edit.Config = old.serverConfig
				edit.Config.Keys = []string{"Bearer"}
				edit.Values = map[string]string{"Bearer": value}
			}
			c := edit.Config
			if err := c.validate(); err != nil {
				return nil, err
			}
			if slices.ContainsFunc(env.Servers, func(t registeredServer) bool { return t.ID != edit.Server && strings.EqualFold(t.Name, c.Name) }) {
				return nil, errors.New("Choose a unique server name in this environment.")
			}
			if len(c.Args) == 0 {
				c.Args = nil
			}
			next := registeredServer{serverConfig: c, ID: old.ID, Enabled: old.Enabled, global: r.Global}
			next.OAuth = r.Action == "readSignIn" || old.OAuth && len(edit.Values) == 0 && len(c.Keys) > 0
			if r.Action == "readSignIn" {
				next.Enabled = true
			}
			if i < 0 {
				if len(env.Servers) >= 32 {
					return nil, errors.New("This environment already has 32 servers.")
				}
				next.ID = rand.Text()
				next.Enabled = true
				i = len(env.Servers)
				env.Servers = append(env.Servers, next)
			}
			previous := v.Refs[old.ID]
			created, err = s.replaceValues(&v, old, next, edit.Values)
			if err != nil {
				return nil, err
			}
			if previous != "" && previous != v.Refs[next.ID] {
				obsolete = append(obsolete, secretAccount(space, old, previous))
			}
			env.Servers[i] = next
		case "deleteServer":
			forget(old)
			env.Servers = slices.Delete(env.Servers, i, i+1)
		case "enableServer":
			if old.NeedsValues && r.Enabled {
				return nil, errors.New("Edit this server and enter or remove all missing values before enabling it.")
			}
			if !r.Enabled {
				env.Servers[i].Last = nil
			}
			env.Servers[i].Enabled = r.Enabled
		case "startDiscovery":
			if r.Global {
				local, project, err := openRegistry(ctx, s.project.Space)
				if err != nil {
					return nil, err
				}
				local.Close()
				if project.Overrides[old.ID] == "off" {
					return nil, errSelection
				}
			}
			return s.startDiscovery(old, v.Refs[old.ID], v.Version)
		case "readDiscovery":
			result, err := s.readDiscovery(r.Token, old.ID, v.Version, r.Global)
			if err != nil || result == nil {
				return nil, err
			}
			env.Servers[i].Last = result
		default:
			return nil, errors.New("Unknown environment setting.")
		}
	}
	if err := v.commit(ctx, db); err != nil {
		if created != "" {
			s.vault().remove(created)
		}
		return nil, err
	}
	for _, account := range obsolete {
		if s.vault().remove(account) != nil {
			v.Warning = "Saved. An old GhostPlex item could not be removed from Keychain."
		}
	}
	return v.environmentView, nil
}
