package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// gh owns its login. Never export a CLI token, inherit token overrides or run
// in a repository. Only native operations construct endpoints and arguments.
type ghIdentity struct {
	Login string
	ID    int64
}
type ghAPI func(context.Context, string, any, any) error

var errGHLogin = errors.New("Cannot verify the GitHub CLI login. Sign in with gh auth login for github.com, then try again.")
var errGHChanged = errors.New("GitHub CLI account changed. Switch back or check the repository again with the new account.")

func ghPath() (string, error) {
	for _, path := range []string{"/opt/homebrew/bin/gh", "/usr/local/bin/gh", "/usr/bin/gh"} {
		if fi, e := os.Stat(path); e == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0111 != 0 {
			return path, nil
		}
	}
	return "", errors.New("GitHub CLI not found. Install gh, then sign in with gh auth login.")
}

func runGH(ctx context.Context, endpoint string, body, out any) error {
	path, err := ghPath()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return errGHLogin
	}
	if !strings.HasPrefix(endpoint, "/") || strings.HasPrefix(endpoint, "//") || strings.ContainsAny(endpoint, "{}\r\n") {
		return errResources
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	args := []string{"api", "--hostname", "github.com", "--include"}
	var input []byte
	if body != nil {
		input, err = json.Marshal(body)
		if err != nil {
			return errResources
		}
		args = append(args, "--method", "POST", "--input", "-")
	} else {
		args = append(args, "--method", "GET")
	}
	cmd := exec.CommandContext(ctx, path, append(args, endpoint)...)
	cmd.Dir = "/"
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "GH_NO_EXTENSION_UPDATE_NOTIFIER=1", "NO_COLOR=1"}
	cmd.Stdin = bytes.NewReader(input)
	stdout := capture{limit: 2 << 20}
	cmd.Stdout = &stdout
	err = cmd.Run()
	// Never relay headers, stderr or unprojected error bodies to the web view.
	raw := stdout.buf.Bytes()
	if first, _, ok := bytes.Cut(raw, []byte("\n")); ok {
		fields := strings.Fields(string(first))
		if len(fields) > 1 && strings.HasPrefix(fields[0], "HTTP/") {
			if n, e := strconv.Atoi(fields[1]); e == nil && n >= 300 && n <= 599 {
				return githubHTTPError(n)
			}
		}
	}
	if err != nil || stdout.truncated {
		return errors.New("GitHub CLI request failed or exceeded 2 MiB. Check your login and connection. Check GitHub before retrying a write.")
	}
	_, data, ok := bytes.Cut(raw, []byte("\r\n\r\n"))
	if !ok {
		_, data, ok = bytes.Cut(raw, []byte("\n\n"))
	}
	if !ok || json.Unmarshal(data, out) != nil {
		return errors.New("Unexpected GitHub CLI response. Check GitHub before retrying a write.")
	}
	return nil
}

func (s *session) callGH(ctx context.Context, path string, body, out any) error {
	if s.ghAPI != nil {
		return s.ghAPI(ctx, path, body, out)
	}
	return runGH(ctx, path, body, out)
}

func (s *session) cliUser(ctx context.Context) (ghIdentity, error) {
	var who ghIdentity
	if err := s.callGH(ctx, "/user", nil, &who); err != nil {
		if errors.Is(err, githubHTTPError(401)) {
			return who, errGHLogin
		}
		return who, fmt.Errorf("Check gh auth status for github.com. %w", err)
	}
	if who.ID <= 0 || who.Login == "" {
		return who, errGHLogin
	}
	return who, nil
}

func cliPrefix(id int64) string   { return fmt.Sprintf("gh:%d:", id) }
func (a githubAccount) cli() bool { return strings.HasPrefix(a.ID, "gh:") }

// CLI account handles carry the immutable GitHub user ID and a random
// generation. Reconnecting after disconnect never restores an old grant.
type githubAccess struct {
	s     *session
	token string
	cli   ghIdentity
}

func (a githubAccess) verify(ctx context.Context) error {
	who, err := a.s.cliUser(ctx)
	if err != nil {
		return err
	}
	if who != a.cli {
		return errGHChanged
	}
	return nil
}
func (a githubAccess) api(ctx context.Context, path string, body, out any) error {
	if a.cli.ID == 0 {
		return a.s.githubJSON(ctx, a.token, path, body, out)
	}
	if err := a.verify(ctx); err != nil {
		return err
	}
	if body != nil {
		return a.s.callGH(ctx, path, body, out)
	}
	return a.readAfterLogin(ctx, path, out)
}

// The caller has just verified or discovered the active account. Discard
// read results if the login changed while the request was in flight.
func (a githubAccess) readAfterLogin(ctx context.Context, path string, out any) error {
	if err := a.s.callGH(ctx, path, nil, out); err != nil {
		return err
	}
	return a.verify(ctx)
}

func (a githubAccess) git(ctx context.Context, dir string, args ...string) (string, error) {
	if a.cli.ID == 0 {
		return gitCommand(ctx, dir, a.token, args...)
	}
	if err := a.verify(ctx); err != nil {
		return "", err
	}
	path, err := ghPath()
	if err != nil {
		return "", err
	}
	return gitWithAuth(ctx, dir, "", path, args...)
}
