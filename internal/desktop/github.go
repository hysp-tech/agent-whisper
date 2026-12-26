package desktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Only native code sees a device code or a saved token. The web view gets
// the short user code and an account handle, never a reusable credential.
type githubAccount struct{ ID, Login string }
type githubDevice struct {
	code, client  string
	interval      time.Duration
	next, expires time.Time
}

func githubClientID() string { return strings.TrimSpace(os.Getenv("GHOSTPLEX_GITHUB_CLIENT_ID")) }
func (v *resourceView) hasAccount(id string) bool {
	return id == "" || slices.ContainsFunc(v.Accounts, func(a githubAccount) bool { return a.ID == id })
}

func (s *session) githubAccounts(ctx context.Context) ([]githubAccount, error) {
	rows, err := s.registry.QueryContext(ctx, "SELECT id,login FROM github_accounts ORDER BY login")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var accounts []githubAccount
	for rows.Next() {
		var a githubAccount
		if err := rows.Scan(&a.ID, &a.Login); err != nil {
			return nil, err
		}
		accounts = append(accounts, a)
	}
	return accounts, rows.Err()
}

func (s *session) githubAccess(ctx context.Context, id string) (githubAccess, error) {
	a := githubAccess{s: s}
	if id == "" {
		return a, nil
	}
	var login string
	if err := s.registry.QueryRowContext(ctx, "SELECT login FROM github_accounts WHERE id=?", id).Scan(&login); err != nil {
		return a, errResources
	}
	if strings.HasPrefix(id, "gh:") {
		var n int64
		if _, err := fmt.Sscanf(id, "gh:%d:", &n); err != nil || n <= 0 || !strings.HasPrefix(id, cliPrefix(n)) {
			return a, errResources
		}
		a.cli = ghIdentity{Login: login, ID: n}
		return a, nil
	}
	token, err := s.vault().get("github:" + id)
	if err != nil || token == "" {
		reason := "unavailable"
		var status keychainStatus
		if errors.As(err, &status) {
			reason = status.Error()
		}
		return a, fmt.Errorf("GitHub account @%s: Keychain %s. Use GitHub CLI or reconnect the account.", login, reason)
	}
	a.token = token
	return a, nil
}

type githubHTTPError int

func (status githubHTTPError) Error() string {
	return fmt.Sprintf("GitHub returned HTTP %d. Check repository, branch, sign-in, permissions and rate limits.", status)
}

func (s *session) githubJSON(ctx context.Context, token, endpoint string, body any, out any) error {
	target := "https://api.github.com" + endpoint
	if endpoint == "/login/device/code" || endpoint == "/login/oauth/access_token" {
		target = "https://github.com" + endpoint
	}
	method := "GET"
	var data []byte
	if body != nil {
		method = "POST"
		data, _ = json.Marshal(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(data))
	if err != nil {
		return errors.New("Invalid GitHub request.")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "GhostPlex-Desktop")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := http.Client{Timeout: 12 * time.Second, Transport: s.githubTransport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("GitHub connection failed. Check the destination before retrying a write.")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return githubHTTPError(resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20+1))
	if err != nil || len(raw) > 2<<20 || (token != "" && bytes.Contains(raw, []byte(token))) || json.Unmarshal(raw, out) != nil {
		return errors.New("GitHub response unavailable or too large. Check GitHub before retrying a write.")
	}
	return nil
}

func (s *session) githubAction(ctx context.Context, r request) (any, error) {
	var token string
	switch r.Action {
	case "githubTokenPage", "githubDevicePage":
		// Only open fixed GitHub destinations, never a URL from the renderer or API.
		target := "https://github.com/settings/personal-access-tokens/new?name=GhostPlex"
		if r.Action == "githubDevicePage" {
			if s.device == nil || time.Now().After(s.device.expires) {
				return nil, errors.New("Start GitHub sign-in first.")
			}
			target = "https://github.com/login/device"
		}
		if exec.CommandContext(ctx, "/usr/bin/open", target).Run() != nil {
			return nil, fmt.Errorf("Open %s in your browser.", target)
		}
		return nil, nil
	case "githubDevice":
		client := githubClientID()
		if client == "" {
			return nil, errors.New("Configure a device-enabled GitHub App client ID first.")
		}
		var d struct {
			Code     string `json:"device_code"`
			User     string `json:"user_code"`
			URI      string `json:"verification_uri"`
			Expires  int    `json:"expires_in"`
			Interval int
		}
		err := s.githubJSON(ctx, "", "/login/device/code", map[string]string{"client_id": client}, &d)
		if err != nil || d.Code == "" || d.User == "" || d.URI != "https://github.com/login/device" || d.Expires <= 0 {
			return nil, errors.New("Cannot start GitHub device sign-in. Check app configuration.")
		}
		interval := time.Duration(max(5, d.Interval)) * time.Second
		s.device = &githubDevice{d.Code, client, interval, time.Now().Add(interval), time.Now().Add(time.Duration(d.Expires) * time.Second)}
		return d.User, nil
	case "githubCancel":
		s.device = nil
		return nil, nil
	case "githubPoll":
		d := s.device
		if d == nil || time.Now().After(d.expires) {
			return nil, errors.New("GitHub sign-in expired.")
		}
		if time.Now().Before(d.next) {
			return nil, nil
		}
		var res struct {
			Token string `json:"access_token"`
			Error string
		}
		err := s.githubJSON(ctx, "", "/login/oauth/access_token", map[string]string{"client_id": d.client, "device_code": d.code, "grant_type": "urn:ietf:params:oauth:grant-type:device_code"}, &res)
		if err != nil {
			return nil, err
		}
		if res.Error == "slow_down" {
			d.interval += 5 * time.Second
		}
		d.next = time.Now().Add(d.interval)
		if res.Error == "authorization_pending" || res.Error == "slow_down" {
			return nil, nil
		}
		s.device = nil
		token = res.Token
	case "githubConnect":
		token = strings.TrimSpace(r.Token)
	case "githubDisconnect":
		id := r.Resource.Account
		result, err := s.registry.ExecContext(ctx, `DELETE FROM github_accounts WHERE id=?`, id)
		if err != nil {
			return nil, err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return nil, errResources
		}
		if !strings.HasPrefix(id, "gh:") && s.vault().remove("github:"+id) != nil {
			return nil, errors.New("Account disconnected. Remove the leftover GitHub credential in Keychain Access.")
		}
		return nil, nil
	case "githubDiscover":
		access, err := s.githubAccess(ctx, r.Resource.Account)
		if err != nil {
			return nil, err
		}
		if r.Resource.Account == "" || r.ID < 1 || r.ID > 1000 {
			return nil, errResources
		}
		var results []struct {
			Name string `json:"full_name"`
		}
		err = access.api(ctx, fmt.Sprintf("/user/repos?sort=updated&per_page=100&page=%d", r.ID), nil, &results)
		if err != nil {
			return nil, err
		}
		names := []string{}
		for _, row := range results {
			if repoName.MatchString(row.Name) {
				names = append(names, row.Name)
			}
		}
		return names, nil
	default:
		return nil, errResources
	}
	if len(token) < 10 || len(token) > 1024 || strings.ContainsAny(token, "\x00\r\n \t") {
		return nil, errors.New("GitHub sign-in declined or token invalid.")
	}
	var user struct{ Login string }
	if err := s.githubJSON(ctx, token, "/user", nil, &user); err != nil {
		return nil, err
	}
	if user.Login == "" {
		return nil, errResources
	}
	id := rand.Text()
	if err := s.vault().put("github:"+id, token); err != nil {
		return nil, errKeychain
	}
	if _, err := s.registry.ExecContext(ctx, "INSERT INTO github_accounts VALUES(?,?)", id, user.Login); err != nil {
		s.vault().remove("github:" + id)
		return nil, err
	}
	return githubAccount{id, user.Login}, nil
}

// Project only the documented fields needed for review. Never follow URLs
// from a response. In particular, a PR's head may belong to another owner.
type githubRow struct {
	Name        string                     `json:"name,omitempty"`
	Path        string                     `json:"path,omitempty"`
	FullName    string                     `json:"full_name,omitempty"`
	Visibility  string                     `json:"visibility,omitempty"`
	Default     string                     `json:"default_branch,omitempty"`
	Description string                     `json:"description,omitempty"`
	Number      int                        `json:"number,omitempty"`
	Title       string                     `json:"title,omitempty"`
	State       string                     `json:"state,omitempty"`
	Body        string                     `json:"body,omitempty"`
	URL         string                     `json:"html_url,omitempty"`
	Status      string                     `json:"status,omitempty"`
	Conclusion  string                     `json:"conclusion,omitempty"`
	Pull        json.RawMessage            `json:"pull_request,omitempty"`
	Head        *struct{ SHA, Ref string } `json:"head,omitempty"`
}

type githubTip struct {
	Branch      string `json:"branch"`
	SHA         string `json:"sha,omitempty"`
	Committed   string `json:"committed_at,omitempty"`
	Unavailable string `json:"unavailable,omitempty"`
}

var searchTerm = regexp.MustCompile(`^[a-zA-Z0-9_./-]{1,100}$`)

func (s *session) githubOperation(ctx context.Context, x resource, p resourceOp) (string, error) {
	access, err := s.githubAccess(ctx, x.Account)
	if err != nil {
		return "", err
	}
	root := "/repos/" + x.Name
	num := strconv.Itoa(p.Number)
	get := func(path string, out any) error { return access.api(ctx, path, nil, out) }
	var row githubRow
	var rows []githubRow
	var out any = &row
	switch p.Tool {
	case "github_repository", "github_metadata":
		err = get(root, &row)
		if errors.Is(err, githubHTTPError(http.StatusNotFound)) {
			if x.Account == "" {
				return "", errors.New("GitHub returned HTTP 404. This anonymous check cannot see private repositories. Check the owner and repository name or choose an account with access. Choose Use GitHub CLI to check with your signed-in account.")
			}
			if access.cli.ID != 0 {
				return "", fmt.Errorf("GitHub returned HTTP 404 for @%s. Check the repository name and this account’s access.", access.cli.Login)
			}
			return "", errors.New("GitHub returned HTTP 404. Check the owner and repository name, then confirm the saved account and its token have access to this repository.")
		}
		if err == nil && !strings.EqualFold(row.FullName, x.Name) {
			return "", errors.New("GitHub did not return the requested repository. Check the owner and name.")
		}
		if err == nil && p.Tool == "github_repository" {
			// The repository endpoint's pushed_at is not a commit timestamp.
			// Keep settings checks metadata-only and project just the branch tip in chat.
			branch := x.Branch
			if branch == "" {
				branch = row.Default
			}
			if branch != "" {
				var commits []struct {
					SHA    string
					Commit struct{ Committer struct{ Date time.Time } }
				}
				tip := githubTip{Branch: branch}
				e := get(root+"/commits?per_page=1&sha="+url.QueryEscape(branch), &commits)
				switch {
				case errors.Is(e, githubHTTPError(409)), e == nil && len(commits) == 0:
					tip.Unavailable = "No commits returned."
				case errors.Is(e, githubHTTPError(403)), errors.Is(e, githubHTTPError(404)):
					tip.Unavailable = "Check branch and repository contents access."
				case e != nil:
					return "", e
				case len(commits) != 1 || !gitSHA.MatchString(commits[0].SHA) || commits[0].Commit.Committer.Date.IsZero():
					return "", errors.New("GitHub returned incomplete commit details.")
				default:
					tip.SHA = commits[0].SHA
					tip.Committed = commits[0].Commit.Committer.Date.In(time.Local).Format(time.RFC3339)
				}
				out = struct {
					githubRow
					Tip githubTip `json:"latest_commit"`
				}{row, tip}
			}
		}
	case "github_read_file":
		path := root + "/contents/" + (&url.URL{Path: p.Path}).EscapedPath()
		if x.Branch != "" {
			path += "?ref=" + url.QueryEscape(x.Branch)
		}
		var file struct{ Type, Content, Encoding string }
		if err = get(path, &file); err != nil {
			return "", err
		}
		raw, e := base64.StdEncoding.DecodeString(file.Content)
		if e != nil || file.Type != "file" || file.Encoding != "base64" || (access.token != "" && bytes.Contains(raw, []byte(access.token))) {
			return "", errors.New("Not a supported text file.")
		}
		return textResult(raw)
	case "github_search_code":
		var result struct{ Items []githubRow }
		err = get("/search/code?per_page=20&q="+url.QueryEscape(p.Query+" repo:"+x.Name), &result)
		out = result.Items
	case "github_list_issues", "github_list_prs":
		suffix := "/issues"
		if p.Tool == "github_list_prs" {
			suffix = "/pulls"
		}
		err = get(root+suffix+"?state=open&per_page=20", &rows)
		if suffix == "/issues" {
			rows = slices.DeleteFunc(rows, func(r githubRow) bool { return r.Pull != nil })
		}
		for i := range rows {
			rows[i].Body = ""
		}
		out = rows
	case "github_read_pr", "github_checks":
		err = get(root+"/pulls/"+num, &row)
		if err == nil && p.Tool == "github_checks" {
			if row.Head == nil || !regexp.MustCompile(`^[a-f0-9]{40}$`).MatchString(row.Head.SHA) {
				return "", errResources
			}
			var checks struct {
				Runs []githubRow `json:"check_runs"`
			}
			err = get(root+"/commits/"+row.Head.SHA+"/check-runs?per_page=30", &checks)
			out = checks.Runs
		}
	case "github_create_issue":
		err = access.api(ctx, root+"/issues", map[string]string{"title": p.Title, "body": p.Body}, &row)
	case "github_comment":
		err = access.api(ctx, root+"/issues/"+num+"/comments", map[string]string{"body": p.Body}, &row)
	case "github_create_pr":
		err = access.api(ctx, root+"/pulls", map[string]any{"title": p.Title, "body": p.Body, "head": p.Head, "base": p.Base, "draft": true}, &row)
	default:
		return "", errResources
	}
	if err != nil {
		return "", err
	}
	if p.write() {
		row.Body = ""
	}
	raw, _ := json.MarshalIndent(out, "", "  ")
	return textResult(raw)
}
