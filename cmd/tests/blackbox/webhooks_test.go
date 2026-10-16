//go:build !windows

package blackbox

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

const webhookSecret = "webhook-secret-for-the-tests"

func githubDelivery(t *testing.T, e *env, event string, payload interface{}, secret string) *polotest.Response {
	t.Helper()
	body, _ := json.Marshal(payload)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return e.polo.Do(nil, http.MethodPost, "/_polo_/webhooks/github", string(body),
		"Content-Type", "application/json",
		"X-GitHub-Event", event,
		"X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
}

// F07: a push reaches Polo through a webhook (no waiting for fetch.interval, 60 s here),
// a closed pull request stops the sessions of its branch
func TestGitHubWebhooks(t *testing.T) {
	t.Parallel()
	fixedSince(t, "F07: webhooks are new in v2")
	e := startEnv(t, envOptions{
		globalExtra: []string{"webhooks:", "  github:", "    secret: " + webhookSecret},
		prepare: func(repo *polotest.Repository) {
			repo.Commit("feature/pr", "pull request", map[string]string{"pr.txt": "pr\n"})
		},
	})
	repository := map[string]string{"clone_url": e.repo.Path}

	if r := githubDelivery(t, e, "ping", map[string]interface{}{"repository": repository}, webhookSecret); r.StatusCode != http.StatusOK {
		t.Fatalf("ping: %d %s", r.StatusCode, r.Body)
	}
	if r := githubDelivery(t, e, "push", map[string]interface{}{"repository": repository}, "wrong secret"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong signature: %d", r.StatusCode)
	}

	// A new commit, announced by the webhook
	head := e.repo.Commit("main", "pushed", map[string]string{"pushed.txt": "pushed\n"})
	r := githubDelivery(t, e, "push", map[string]interface{}{"ref": "refs/heads/main", "repository": repository}, webhookSecret)
	if r.StatusCode != http.StatusAccepted {
		t.Fatalf("push: %d %s", r.StatusCode, r.Body)
	}
	polotest.Eventually(t, 10*time.Second, "the pushed commit", func() bool {
		branches := asObject(t, e.application("app")["branchesMap"])
		main, ok := branches["main"].(map[string]interface{})
		return ok && main["hash"] == head
	})

	// The pull request closes: its session stops
	session := e.createSession("feature/pr", "app")
	uuid := session["uuid"].(string)
	e.waitForStatus(uuid, "started")
	r = githubDelivery(t, e, "pull_request", map[string]interface{}{
		"action": "closed", "pull_request": map[string]interface{}{"head": map[string]string{"ref": "feature/pr"}}, "repository": repository,
	}, webhookSecret)
	if r.StatusCode != http.StatusAccepted {
		t.Fatalf("pull_request: %d %s", r.StatusCode, r.Body)
	}
	polotest.Eventually(t, 15*time.Second, "the session of the pull request to stop", func() bool {
		return e.sessionByCheckout("feature/pr") == nil
	})
}

// Without a secret there is no endpoint
func TestWebhooksNeedASecret(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{})
	r := e.polo.Do(nil, http.MethodPost, "/_polo_/webhooks/github", "{}", "X-GitHub-Event", "push")
	if r.StatusCode == http.StatusAccepted || r.StatusCode == http.StatusOK {
		t.Fatalf("webhook without a secret configured: %d", r.StatusCode)
	}
}

func TestGitLabWebhooks(t *testing.T) {
	t.Parallel()
	fixedSince(t, "F07: webhooks are new in v2")
	e := startEnv(t, envOptions{
		globalExtra: []string{"webhooks:", "  gitlab:", "    secret: " + webhookSecret},
		prepare: func(repo *polotest.Repository) {
			repo.Commit("feature/mr", "merge request", map[string]string{"mr.txt": "mr\n"})
		},
	})
	deliver := func(token string, payload interface{}) *polotest.Response {
		body, _ := json.Marshal(payload)
		return e.polo.Do(nil, http.MethodPost, "/_polo_/webhooks/gitlab", string(body),
			"Content-Type", "application/json", "X-Gitlab-Token", token)
	}
	project := map[string]string{"git_http_url": e.repo.Path}
	if r := deliver("wrong", map[string]interface{}{"object_kind": "push", "project": project}); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", r.StatusCode)
	}
	head := e.repo.Commit("main", "pushed", map[string]string{"pushed.txt": "pushed\n"})
	if r := deliver(webhookSecret, map[string]interface{}{"object_kind": "push", "project": project}); r.StatusCode != http.StatusAccepted {
		t.Fatalf("push: %d %s", r.StatusCode, r.Body)
	}
	polotest.Eventually(t, 10*time.Second, "the pushed commit", func() bool {
		main, ok := asObject(t, e.application("app")["branchesMap"])["main"].(map[string]interface{})
		return ok && main["hash"] == head
	})
	uuid := e.createSession("feature/mr", "app")["uuid"].(string)
	e.waitForStatus(uuid, "started")
	deliver(webhookSecret, map[string]interface{}{"object_kind": "merge_request", "project": project,
		"object_attributes": map[string]string{"state": "merged", "source_branch": "feature/mr"}})
	polotest.Eventually(t, 15*time.Second, "the session of the merge request to stop", func() bool {
		return e.sessionByCheckout("feature/mr") == nil
	})
}
