// Package desktop presents a local project in a single window.
package desktop

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hysp-tech/ghostplex/internal/project"
	"github.com/hysp-tech/ghostplex/internal/sac"
)

// A serial bridge serves one window and one review at a time. Neither the
// project path nor the original draft is ever accepted from the web view.
type session struct {
	resourceReview            *resourceReview
	pauses                    *resourcePauses
	githubTransport           http.RoundTripper
	ghAPI                     ghAPI
	githubPlan                *githubPlan
	device                    *githubDevice
	registry                  *sql.DB
	pickedFolder, folderToken string
	project                   project.Project
	initial                   string
	current                   *review
	preview                   *dispatchPlan
	connection                *connectionPreview
	jobs                      map[string]*job
	catalog                   *catalogJob
	python                    *pythonJob
	discovery                 *discoveryJob
	signIn                    *signInJob
	gateway                   *gatewayJob
	gatewayReview             *gatewayReview
	envVault                  environmentVault
	debug                     *chatReports
}

type request struct {
	Answer                        bool // Explicitly send this reviewed read back to the original chat.
	budgeted                      bool // From the saved harness profile, never from the renderer.
	Resource                      resource
	ResourceEpoch, Worktree       string
	Repositories                  []string
	Scope, Destination, NewThread string
	Workspace                     workspaceSettings
	WorkspaceVersion              int64
	IncludeMemory                 bool
	EnvironmentEdit               environmentEdit
	Global                        bool
	Action, Thread, To            string
	Client, Mode                  string
	Private                       bool
	Revision                      *artifactRevision
	Panel                         *artifactPanel
	Model, Pin                    string
	Tools                         toolPolicy
	PreviousTools                 toolPolicy
	DefaultTools                  toolPolicy
	SetDefault                    bool
	MCPOnly                       bool
	Profiles                      map[string]harnessProfile
	ProfileVersion                int64
	Status                        string
	Background                    string
	Revisions                     []int64
	Enabled                       bool
	Plan                          sac.WorkflowPlan
	Settings                      sac.ThreadSettings
	Changes                       []project.SubscriptionChange
	Replace                       int64
	sac.DesktopPage
	ID, Base                         int64
	Through                          map[string]int64
	ReplyRev                         int64
	ReadProject                      bool
	Token, Code                      string
	Text                             *string // omitted means keep original, including CRLF
	Objective, Constraints, Evidence string  // structured assignment instead of Text
}

type review struct {
	Draft                   sac.Draft
	Head                    int64
	Original, Quoted, Token string
	previewed               bool
	candidate               string
}

type view struct {
	WorkspaceID          string
	Workspaces           []workspaceRecord `json:",omitempty"`
	Project, Root, Space string
	sac.Activity
	ChatAccess   project.Access
	ChatLastCall string
	MuseApp      bool
	Agents       []agent
	Runs         []runStatus
	Conversation *conversation `json:",omitempty"`
}

// Deliberately omit observation internals (probe state, session cursors).
type agent struct {
	Name, Access, Thread, Checked string
	MCP                           project.Access
	LastCall                      string
	HookMissing                   bool
	Seen                          int64
	CanAssign, ProjectDrafts      bool
	CanFollow, Automatic, Pickup  bool
	Supported, Available, Recent  bool
}

func (s *session) snapshot(ctx context.Context, r request) (view, error) {
	if r.Thread == "" {
		r.Thread = s.initial
	}
	runs := s.runs()
	snap, err := s.project.DesktopSnapshot(ctx, r.Thread, r.DesktopPage)
	if err != nil {
		return view{}, err
	}
	v := view{Project: filepath.Base(s.project.Root), Root: s.project.Root, Space: s.project.Space, Activity: snap.Activity, Runs: runs}
	if s.registry != nil {
		v.WorkspaceID = s.spaceID()
		v.Workspaces, err = s.workspaces(ctx)
		if err != nil {
			return view{}, err
		}
		for i := range v.Workspaces {
			w := &v.Workspaces[i]
			if w.ID == v.WorkspaceID {
				v.Project = w.Name
			}
		}
	}
	if r.Private {
		v.Conversation, err = s.conversation(ctx, v.Thread, 0)
		if err != nil {
			return view{}, err
		}
	}
	for _, a := range snap.Agents {
		item := agent{Name: a.Name, Thread: a.Thread, Access: string(a.Access), Checked: a.Observation.Checked, Seen: a.Observation.Seen}
		item.MCP, item.HookMissing = a.Access, a.HookMissing
		item.LastCall = s.project.LastCall(a.Name, a.Access)
		item.CanFollow, item.Automatic, item.Pickup = a.CanFollow, a.Automatic, a.Pickup
		item.CanAssign = a.Access == project.Writer || a.Access == project.ReviewOnly
		switch {
		case a.Unavailable:
			item.MCP = "other configuration"
			item.Access = "Check settings · ghostplex doctor"
			item.CanAssign = false
		case a.HookMissing:
			item.Access += " · missing hook"
		case a.AutoBlocked:
			item.Access += " · auto blocked"
		case a.Automatic:
			item.Access += " · auto-publish on"
		}
		if !a.Unavailable && !a.HookMissing && a.Pickup {
			if a.PickupBlocked {
				item.Access += " · pickup blocked"
			} else {
				item.Access += " · pickup on"
			}
		}
		item.ProjectDrafts = item.CanAssign
		if item.ProjectDrafts {
			_, item.Supported = runtimeFor(a.Name, false)
			_, info := executable(s.project.Root, a.Name)
			item.Available = info != nil
		}
		v.Agents = append(v.Agents, item)
	}
	// Chat shares the claude recipient, never the CLI or Follow permission.
	v.ChatAccess = s.project.DashboardGlobal("desktop")
	if v.ChatAccess == project.ReviewOnly {
		v.ChatLastCall = s.project.LastCall("claude", v.ChatAccess)
		i := slices.IndexFunc(v.Agents, func(a agent) bool { return a.Name == "claude" })
		if i < 0 {
			v.Agents = append(v.Agents, agent{Name: "claude", Access: "Chat · review-only", CanAssign: true})
		} else {
			v.Agents[i].CanAssign = true
			v.Agents[i].Access += " · Chat review-only"
		}
	}
	v.MuseApp = s.project.MuseApp()
	access := s.project.DashboardGlobal("muse")
	if v.MuseApp || access != "" {
		a := agent{Name: "muse", MCP: access, LastCall: s.project.LastCall("muse", access),
			CanAssign: v.MuseApp || access == project.ReviewOnly}
		var modes []string
		if v.MuseApp {
			modes = append(modes, "Copy & paste")
		}
		if access != "" {
			modes = append(modes, "Code · "+string(access))
		}
		a.Access = strings.Join(modes, " · ")
		v.Agents = append(v.Agents, a)
	}
	for i := range v.Agents {
		a := &v.Agents[i]
		for _, stamp := range []string{a.Checked, v.LastPost[a.Name]} {
			if t, err := time.Parse(time.RFC3339, stamp); err == nil && time.Since(t) >= 0 && time.Since(t) < 15*time.Minute {
				a.Recent = true
			}
		}
	}
	return v, nil
}

// Assignments use the normal draft queue. Recheck project settings rather
// than trusting an old picker, and never substitute a new head for the one
// displayed when the user started writing. Propose checks it atomically.
func (s *session) assign(ctx context.Context, r request) (sac.Proposal, error) {
	if !sac.ValidLabel(r.Thread) {
		return sac.Proposal{}, errors.New("provide a valid thread name")
	}
	if r.Text != nil && (r.Objective != "" || r.Constraints != "" || r.Evidence != "") {
		return sac.Proposal{}, errors.New("choose a structured assignment or a plain brief, not both")
	}
	v, err := s.snapshot(ctx, request{Thread: r.Thread})
	if err != nil {
		return sac.Proposal{}, err
	}
	if r.Mode == "capsule" && r.Workflow == nil {
		if !sac.ValidLabel(r.To) || r.To == "user" || r.To == "local" || (r.To == "muse" && !v.MuseApp) {
			return sac.Proposal{}, errors.New("choose a valid capsule recipient; enable Muse app in Connections for muse")
		}
	} else if !slices.ContainsFunc(v.Agents, func(a agent) bool { return a.Name == r.To && a.CanAssign }) {
		return sac.Proposal{}, errors.New("choose an agent enabled for handoffs in Connections")
	}
	store, err := sac.Open(s.project.Space, "user", false)
	if err != nil {
		return sac.Proposal{}, err
	}
	defer store.Close()
	p := sac.Publish{Thread: r.Thread, Base: r.Base, Kind: "handoff", To: r.To}
	if r.Text != nil {
		p.Text = *r.Text
	} else {
		if r.Workflow != nil {
			return sac.Proposal{}, errors.New("provide the workflow brief")
		}
		if strings.TrimSpace(r.Objective) == "" {
			return sac.Proposal{}, errors.New("enter an objective")
		}
		d := sac.Delegation{Objective: r.Objective, Constraints: r.Constraints, Evidence: r.Evidence}
		p.Text = d.Brief()
	}
	if r.Workflow != nil {
		id, err := store.DraftWorkflowStep(ctx, *r.Workflow, r.Replace, p)
		return sac.Proposal{ID: id}, err
	}
	return store.Propose(ctx, p)
}

func (s *session) inspect(ctx context.Context, id int64) (review, error) {
	s.current = nil
	if id <= 0 {
		return review{}, errors.New("select one pending draft")
	}
	// As in ghostplex review, an explicit inspection opens the local reviewer,
	// including upgrading older stores. Polling never opens a writer.
	store, err := sac.Open(s.project.Space, "local", false)
	if err != nil {
		return review{}, err
	}
	defer store.Close()
	drafts, err := store.Drafts(ctx, id)
	if err != nil {
		return review{}, err
	}
	if len(drafts) != 1 {
		return review{}, errors.New("draft no longer pending")
	}
	d := drafts[0]
	v := review{Draft: d, Token: rand.Text(), Quoted: strconv.Quote(d.Text)}
	if d.Kind == "ack" {
		e, err := store.OriginalHandoff(ctx, d)
		if err != nil {
			return review{}, err
		}
		v.Original = fmt.Sprintf("r%d · %s → %s: %q", e.Rev, e.Agent, e.To, e.Text)
	}
	v.Head, err = store.Head(ctx, d.Thread)
	if err != nil {
		return review{}, err
	}
	s.current = &v
	return v, nil
}

func (s *session) handle(ctx context.Context, r request) (any, error) {
	if s.registry != nil && r.Scope != s.spaceID() && !(r.Action == "snapshot" && r.Scope == "") {
		return nil, workspaceChanged
	}
	switch r.Action {
	case "resourceRun":
		out, err := s.resourceAction(ctx, r)
		if err != nil {
			return nil, err
		}
		result := out.(resourceResult)
		// The review has released the thread and worktree locks. Reacquire
		// them through the regular chat path, rechecking scope before sending.
		if chain := result.resume; chain != nil {
			result.resume = nil
			if _, err := s.sendChat(ctx, chain.route, chain); err != nil {
				result.Notice = "Read completed locally, but the result was not sent. " + err.Error()
			} else {
				result.Continuing, result.Output = true, ""
			}
		}
		return result, nil
	case "resourceGHCheck", "resourceGHApply", "resources", "resourceMap", "resourceUnmap", "resourceClone", "resourceAutoReads", "resourceTransfer", "resourceAdd", "resourceSelect", "resourceEdit", "resourceRemove", "resourcePolicy", "resourceReview", "resourceCheckout", "resourceInspect", "githubTokenPage", "githubDevicePage", "githubConnect", "githubDisconnect", "githubDiscover", "githubDevice", "githubPoll", "githubCancel":
		return s.resourceAction(ctx, r)
	case "readWorkspace", "editWorkspace", "createWorkspace", "switchWorkspace", "transferChat", "searchWorkspace":
		return s.workspaceAction(ctx, r)
	case "environmentExample":
		return s.exampleServer(), nil
	case "exportEnvironment", "importEnvironment", "previewEnvironment", "environmentTemplates":
		return s.templateRequest(ctx, r)
	case "mcpUsage":
		return s.mcpUsage(ctx)
	case "setMCPDefaults":
		return nil, s.setMCPDefaults(ctx, r)
	case "projectServer", "startSignIn", "readSignIn", "cancelSignIn", "signOut", "environments", "saveEnvironment", "deleteEnvironment", "saveServer", "deleteServer", "enableServer", "startDiscovery", "readDiscovery", "cancelDiscovery":
		return s.environmentRequest(ctx, r)
	case "setMuseApp":
		return nil, s.project.SetMuseApp(r.Enabled)
	case "capsulePreview", "capsulePosts", "capsuleReply":
		return s.capsule(ctx, r)
	case "testConnection":
		return s.project.TestConnection(ctx, r.Client)
	case "previewDoctor":
		return s.previewDoctor(ctx)
	case "previewConnection":
		return s.previewConnection(r.Client, r.Mode)
	case "cancelConnection":
		s.connection = nil
		return nil, nil
	case "applyConnection":
		return s.applyConnection(ctx, r.Token, r.Code)
	case "snapshot":
		return s.snapshot(ctx, r)
	case "startCatalog", "readCatalog", "cancelCatalog":
		return s.catalogRequest(r)
	case "reviewMCP", "startMCP", "readMCP", "cancelMCP":
		return s.gatewayRequest(ctx, r)
	case "startPython", "readPython", "cancelPython":
		return s.pythonRequest(ctx, r)
	case "saveTools":
		return nil, s.saveTools(ctx, r)
	case "saveProfiles":
		return nil, s.saveProfiles(ctx, r.Profiles)
	case "chatPanel":
		return nil, s.savePanel(ctx, r.Thread, r.Panel)
	case "chatFamily":
		return s.artifactFamily(ctx, r.Thread, r.ID, r.Before)
	case "chatDebug":
		return s.debug.read(r.Thread, r.ID)
	case "chatHistory":
		if r.Before < 1 {
			return nil, errors.New("select an older page")
		}
		return s.conversation(ctx, r.Thread, r.Before)
	case "chatPreview", "chatSend":
		return s.chat(ctx, r)
	case "previewRun":
		return s.previewRun(ctx, r)
	case "cancelRunPreview":
		s.preview = nil
		return nil, nil
	case "startRun":
		return nil, s.startRun(ctx, r)
	case "stopRun":
		return nil, s.stopRun(r.Token)
	case "seen", "reviewResult":
		store, err := sac.Open(s.project.Space, "local", false)
		if err != nil {
			return nil, err
		}
		defer store.Close()
		if r.Action == "seen" {
			return nil, store.MarkSeen(ctx, r.Through)
		}
		return nil, store.ReviewResult(ctx, r.Thread, r.HandoffRev, r.ReplyRev)
	case "createThread", "editThread", "post":
		store, err := sac.Open(s.project.Space, "user", false)
		if err != nil {
			return nil, err
		}
		defer store.Close()
		if r.Action == "post" {
			if r.Text == nil {
				return nil, errors.New("write a message")
			}
			return store.Propose(ctx, sac.Publish{Thread: r.Thread, Base: r.Base, Kind: "message", Text: *r.Text})
		}
		id, err := store.SaveThread(ctx, r.Thread, r.Settings, r.Action == "createThread", r.Text)
		if err == nil && r.Action == "createThread" && s.registry != nil {
			if e := s.seedResources(ctx, r.Thread); e != nil {
				return nil, errors.New("Thread created, but defaults could not be applied. Check Repos in the new thread.")
			}
		}
		return sac.Proposal{ID: id}, err
	case "subscriptions":
		lock, err := claim(filepath.Join(s.project.Space, "subscriptions.lock"))
		if err != nil {
			return nil, errors.New("cannot lock Follow settings; try again")
		}
		defer lock.Close()
		return nil, s.project.SetSubscriptions(r.Thread, r.Changes)
	case "createWorkflow":
		v, err := s.snapshot(ctx, request{})
		if err != nil {
			return nil, err
		}
		for _, task := range r.Plan.Tasks {
			if !slices.ContainsFunc(v.Agents, func(a agent) bool { return a.Name == task.To && a.CanAssign }) {
				return nil, errors.New("choose agents enabled for handoffs in Connections")
			}
		}
		store, err := sac.Open(s.project.Space, "user", false)
		if err != nil {
			return nil, err
		}
		defer store.Close()
		return nil, store.CreateWorkflow(ctx, r.Plan)
	case "assign":
		return s.assign(ctx, r)
	case "inspect":
		return s.inspect(ctx, r.ID)
	}
	v := s.current
	if v == nil || r.Token != v.Token {
		return nil, errors.New("review expired; reopen this draft")
	}
	switch r.Action {
	case "cancel":
		s.current = nil
		return nil, nil
	case "preview":
		v.previewed = false
		if v.Head != v.Draft.Base {
			return nil, sac.ErrConflict
		}
		candidate := v.Draft.Publish
		if r.Text != nil {
			candidate.Text = *r.Text
		}
		if err := candidate.Validate(); err != nil {
			return nil, err
		}
		v.candidate, v.Quoted = candidate.Text, strconv.Quote(candidate.Text)
		v.Token, v.previewed = rand.Text(), true
		return *v, nil
	case "publish", "discard":
		var approved *string
		if r.Action == "publish" {
			if !v.previewed || r.Text != nil {
				return nil, errors.New("preview the exact version before publishing")
			}
			approved = &v.candidate
		}
		store, err := sac.Open(s.project.Space, "local", false)
		if err != nil {
			return nil, err
		}
		defer store.Close()
		e, err := store.Resolve(ctx, v.Draft, approved)
		if err != nil {
			return nil, err
		}
		s.current = nil
		if approved == nil {
			return "Draft discarded. Nothing published.", nil
		}
		return fmt.Sprintf("Published on #%s · r%d as %s", e.Thread, e.Rev, e.Agent), nil
	default:
		return nil, errors.New("unknown dashboard action")
	}
}

// Return data, never executable script. Only the embedded main frame can call this.
func (s *session) respond(raw string) string {
	var r request
	var reply struct {
		Data  any
		Error string
	}
	err := json.Unmarshal([]byte(raw), &r)
	if err == nil {
		reply.Data, err = s.handle(context.Background(), r)
	}
	if err != nil {
		reply.Error = err.Error()
	}
	b, err := json.Marshal(reply)
	if err != nil {
		return `{"Error":"Cannot display this result"}`
	}
	return string(b)
}
