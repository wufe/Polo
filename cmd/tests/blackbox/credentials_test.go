//go:build !windows

package blackbox

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

// gitServer serves the repositories of a folder over smart HTTP (git http-backend), to
// requests signed in with one of its passwords only. Without credentials it asks for them (401 and
// WWW-Authenticate: Basic); a wrong password gets a 503, as ibis answers an unknown API key.
type gitServer struct {
	URL      string
	mu       sync.Mutex
	unsigned int
	refused  int
}

func newGitServer(t *testing.T, root string, passwords ...string) *gitServer {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	backend := &cgi.Handler{
		Path:       gitPath,
		Args:       []string{"http-backend"},
		Env:        []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"},
		InheritEnv: []string{"PATH"},
	}
	s := &gitServer{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, given, ok := r.BasicAuth()
		switch {
		case !ok:
			s.mu.Lock()
			s.unsigned++
			s.mu.Unlock()
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(http.StatusUnauthorized)
		case !slices.Contains(passwords, given):
			s.mu.Lock()
			s.refused++
			s.mu.Unlock()
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			backend.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(server.Close)
	s.URL = server.URL
	return s
}

func randomSecret(t *testing.T) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "polo-test-" + hex.EncodeToString(b)
}

// gitHome is a HOME whose git configuration has a credential helper recording what it is
// asked (the user's own: osxkeychain, store), and the environment running Polo with it
func gitHome(t *testing.T) (env []string, recorded string) {
	t.Helper()
	home := t.TempDir()
	recorded = filepath.Join(home, "recorded")
	helper := filepath.Join(home, "record.sh")
	script := fmt.Sprintf("#!/bin/sh\n{ echo \"$1\"; cat; } >> %s\n", recorded)
	if err := os.WriteFile(helper, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(fmt.Sprintf("[credential]\n\thelper = %s\n", helper)), 0644); err != nil {
		t.Fatal(err)
	}
	// Without the system's configuration: it may name the real keychain
	return []string{"HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "XDG_CONFIG_HOME=" + filepath.Join(home, ".config")}, recorded
}

// assertSecretNowhere fails when secret is in what Polo shows, logs or leaves in the clones
func (e *env) assertSecretNowhere(secret string, uuid string, folders ...string) {
	e.t.Helper()
	places := map[string]string{
		"the status (API)":    string(e.polo.Get("/_polo_/api/status").Body),
		"the session logs":    string(e.polo.Get("/_polo_/api/session/" + uuid + "/logs/<none>").Body),
		"the manager":         string(e.polo.Get("/_polo_/").Body),
		"Polo's log":          e.polo.Log(),
		"the application API": string(e.polo.Get("/_polo_/api/application/app/graph").Body),
	}
	for _, folder := range folders {
		config, err := os.ReadFile(filepath.Join(folder, ".git", "config"))
		if err != nil {
			e.t.Fatal(err)
		}
		places[folder+"/.git/config"] = string(config)
	}
	for place, content := range places {
		if strings.Contains(content, secret) {
			e.t.Errorf("the secret is in %s", place)
		}
	}
}

// Polo's own git commands sign in with credentials (clone, fetch, the contents a partial clone
// fetches when a checkout needs them), through a helper of their own: the key is never shown,
// written or handed to the user's helpers, nor to the commands of the sessions, which see none
// of the secrets the configuration reads from the environment (another application's key,
// the cookie and webhook secrets)
func TestCredentialsSignInPolosGitCommandsAlone(t *testing.T) {
	fixedSince(t, "credentials are new in v2")
	t.Parallel()
	secret, otherSecret, cookieSecret, webhookSecret := randomSecret(t), randomSecret(t), randomSecret(t), randomSecret(t)
	homeEnv, recorded := gitHome(t)
	var server *gitServer
	e := startEnv(t, envOptions{files: monorepo, prepare: servedOverFile,
		apps: func(remote string) []polotest.App {
			server = newGitServer(t, filepath.Dir(remote), secret, otherSecret)
			url := server.URL + "/" + filepath.Base(remote)
			return []polotest.App{
				{Name: "app", Remote: url, IsDefault: true,
					ExtraCommands: []string{"env > session-env.txt"},
					Extra:         "credentials:\n  password: ${POLO_TEST_GIT_KEY}\n" + pathsConfiguration},
				{Name: "other", Remote: url, Extra: "credentials:\n  password: ${POLO_TEST_OTHER_KEY}\n"},
			}
		},
		globalExtra: []string{"auth:", "  cookie_secret: ${POLO_TEST_COOKIE_SECRET}", "webhooks:", "  github:", "    secret: ${POLO_TEST_WEBHOOK_SECRET}"},
		env: append(homeEnv, "POLO_TEST_GIT_KEY="+secret, "POLO_TEST_OTHER_KEY="+otherSecret,
			"POLO_TEST_COOKIE_SECRET="+cookieSecret, "POLO_TEST_WEBHOOK_SECRET="+webhookSecret, "POLO_TEST_PLAIN=visible"),
	})

	session := e.builtSession("main")
	folder := e.sessionFolder("app", session["commitID"].(string))
	assertCheckout(t, folder, inPaths, outPaths)
	if missingContents(t, folder) < len(outPaths) {
		t.Errorf("the session's clone is not partial")
	}
	// A fetch after a push, signed in too
	commit := e.repo.Commit("main", "Later", map[string]string{"apps/web/index.txt": "web 2\n"})
	if r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/application/app/fetch", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("fetch: %d %s", r.StatusCode, r.Body)
	}
	polotest.Eventually(t, 20*time.Second, "the new commit fetched", func() bool {
		return e.graphCommit("main", commit) != nil
	})

	base := filepath.Join(e.polo.Home, ".sessions", "app", "_base")
	e.assertSecretNowhere(secret, session["uuid"].(string), base, folder)
	sessionEnv, err := os.ReadFile(filepath.Join(folder, "session-env.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"its key": secret, "another application's key": otherSecret,
		"the cookie secret": cookieSecret, "the webhook secret": webhookSecret, "the helper's variables": "POLO_GIT_"} {
		if strings.Contains(string(sessionEnv), value) {
			t.Errorf("the commands of the session got %s", name)
		}
	}
	// The rest of Polo's environment they keep
	mustContain(t, "the environment of the session", string(sessionEnv), "POLO_TEST_PLAIN=visible")
	// The user's helpers were neither asked nor told to store anything for this host
	if content, err := os.ReadFile(recorded); err == nil {
		t.Errorf("the user's credential helper was called:\n%s", strings.ReplaceAll(string(content), secret, "<the secret>"))
	}
	if server.unsigned == 0 {
		t.Errorf("the server never asked for credentials: the test proves nothing")
	}
}

// What git says when it cannot sign in does not name the cause Polo knows
func TestCredentialFailuresAreExplained(t *testing.T) {
	fixedSince(t, "credentials are new in v2")
	t.Parallel()
	secret := randomSecret(t)
	homeEnv, _ := gitHome(t)
	var server *gitServer
	polo := polotest.StartWithEnv(t, append(homeEnv, "POLO_TEST_WRONG_KEY=not-the-key"), func(port int, home string) string {
		repo := polotest.NewRepository(t, map[string]string{"README.md": "x\n"})
		server = newGitServer(t, filepath.Dir(repo.Path), secret)
		remote := server.URL + "/" + filepath.Base(repo.Path)
		app := func(name string, extra string) string {
			return fmt.Sprintf("  - name: %s\n    remote: %s\n    commands:\n      start: []\n      stop: []\n%s", name, remote, extra)
		}
		return polotest.GlobalConfiguration(port, home) + "applications:\n" +
			app("anonymous", "") +
			app("wrong", "    credentials:\n      password: ${POLO_TEST_WRONG_KEY}\n") +
			app("unset", "    credentials:\n      password: ${POLO_TEST_UNSET_KEY}\n")
	})
	e := &env{t: t, polo: polo}
	notification := func(name string) string {
		app := e.application(name)
		if app == nil {
			return ""
		}
		for _, n := range asArray(t, app["notifications"]) {
			if o := asObject(t, n); o["type"] == "git_clone_error" {
				return fmt.Sprint(o["description"])
			}
		}
		return ""
	}
	for name, hint := range map[string]string{
		"anonymous": "put the password or token in credentials.password",
		"wrong":     "ibis answers so on purpose for an API key it does not know",
		"unset":     "credentials.password (${POLO_TEST_UNSET_KEY}) is empty",
	} {
		polotest.Eventually(t, 20*time.Second, "the clone of "+name+" to fail", func() bool { return notification(name) != "" })
		mustContain(t, "the notification of "+name, notification(name), hint)
	}
}

// A secret left in the URL of a remote still works, and is masked wherever Polo shows the remote
func TestSecretsInRemotesAreMasked(t *testing.T) {
	fixedSince(t, "remotes are masked since v2")
	t.Parallel()
	secret := randomSecret(t)
	homeEnv, _ := gitHome(t)
	var server *gitServer
	e := startEnv(t, envOptions{
		apps: func(remote string) []polotest.App {
			server = newGitServer(t, filepath.Dir(remote), secret)
			withSecret := strings.Replace(server.URL, "http://", "http://git:"+secret+"@", 1) + "/" + filepath.Base(remote)
			return []polotest.App{{Name: "app", Remote: withSecret, IsDefault: true}}
		},
		env: homeEnv,
	})
	session := e.builtSession("main")

	remote := asObject(t, e.application("app")["configuration"])["remote"]
	if want := strings.Replace(server.URL, "http://", "http://git:***@", 1) + "/remote"; remote != want {
		t.Fatalf("configuration.remote = %v, want %s", remote, want)
	}
	logs := string(e.polo.Get("/_polo_/api/session/" + session["uuid"].(string) + "/logs/<none>").Body)
	mustContain(t, "the session logs", logs, "http://git:***@")
	mustContain(t, "Polo's log", e.polo.Log(), "has a password or token in its URL")
	// git writes the remote in .git/config: the warning says so, nothing else may show it
	e.assertSecretNowhere(secret, session["uuid"].(string))
}
