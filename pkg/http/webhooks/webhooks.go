// Package webhooks receives the events of git hosts, so that Polo does not have to wait
// for its next fetch: a push fetches the applications of that repository (building their
// watched branches), a closed pull request stops the sessions of its branch.
package webhooks

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/julienschmidt/httprouter"
	"github.com/wufe/polo/pkg/background"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/storage"
	"github.com/wufe/polo/pkg/utils"
)

const maxPayload = 10 << 20

type Handler struct {
	conf         models.WebhooksConfiguration
	applications *storage.Application
	sessions     *storage.Session
	mediator     *background.Mediator
	log          logging.Logger
	// templates has the templates whose remote matches look for their folders now, and names them
	templates func(matches func(remote string) bool) []string
}

func NewHandler(conf models.WebhooksConfiguration, applications *storage.Application, sessions *storage.Session, mediator *background.Mediator, logger logging.Logger) *Handler {
	return &Handler{conf: conf, applications: applications, sessions: sessions, mediator: mediator, log: logger}
}

// WithTemplates has a push to a repository list the folders of its templates again
func (h *Handler) WithTemplates(kick func(matches func(remote string) bool) []string) *Handler {
	h.templates = kick
	return h
}

// Register adds the endpoints whose secret is configured
func (h *Handler) Register(router *httprouter.Router) {
	if secret := utils.SecretValue(h.conf.GitHub.Secret); secret != "" {
		router.POST("/_polo_/webhooks/github", h.github(secret))
	}
	if secret := utils.SecretValue(h.conf.GitLab.Secret); secret != "" {
		router.POST("/_polo_/webhooks/gitlab", h.gitlab(secret))
	}
}

// event is what Polo needs of a push or pull request event
type event struct {
	remotes []string
	// closedBranch is the branch of a closed pull request
	closedBranch string
}

func (h *Handler) github(secret string) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, _ httprouter.Params) {
		body, ok := readBody(w, r)
		if !ok {
			return
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		if !hmac.Equal([]byte(expected), []byte(r.Header.Get("X-Hub-Signature-256"))) {
			reply(w, http.StatusUnauthorized, "Invalid signature", nil)
			return
		}
		var payload struct {
			Action      string `json:"action"`
			PullRequest struct {
				Head struct {
					Ref string `json:"ref"`
				} `json:"head"`
			} `json:"pull_request"`
			Repository struct {
				CloneURL string `json:"clone_url"`
				SSHURL   string `json:"ssh_url"`
				GitURL   string `json:"git_url"`
				HTMLURL  string `json:"html_url"`
			} `json:"repository"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			reply(w, http.StatusBadRequest, "Invalid payload", nil)
			return
		}
		e := event{remotes: []string{payload.Repository.CloneURL, payload.Repository.SSHURL, payload.Repository.GitURL, payload.Repository.HTMLURL}}
		switch r.Header.Get("X-GitHub-Event") {
		case "ping":
			reply(w, http.StatusOK, "pong", nil)
			return
		case "push":
		case "pull_request":
			if payload.Action == "closed" {
				e.closedBranch = payload.PullRequest.Head.Ref
			}
		default:
			reply(w, http.StatusAccepted, "Ignored", nil)
			return
		}
		h.handle(w, e)
	}
}

func (h *Handler) gitlab(secret string) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, _ httprouter.Params) {
		if subtle.ConstantTimeCompare([]byte(secret), []byte(r.Header.Get("X-Gitlab-Token"))) != 1 {
			reply(w, http.StatusUnauthorized, "Invalid token", nil)
			return
		}
		body, ok := readBody(w, r)
		if !ok {
			return
		}
		type repository struct {
			SSH    string `json:"git_ssh_url"`
			HTTP   string `json:"git_http_url"`
			WebURL string `json:"web_url"`
		}
		var payload struct {
			ObjectKind       string     `json:"object_kind"`
			Project          repository `json:"project"`
			Repository       repository `json:"repository"`
			ObjectAttributes struct {
				State        string `json:"state"`
				SourceBranch string `json:"source_branch"`
			} `json:"object_attributes"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			reply(w, http.StatusBadRequest, "Invalid payload", nil)
			return
		}
		e := event{remotes: []string{payload.Project.SSH, payload.Project.HTTP, payload.Project.WebURL, payload.Repository.SSH, payload.Repository.HTTP}}
		switch payload.ObjectKind {
		case "push", "tag_push":
		case "merge_request":
			if payload.ObjectAttributes.State == "closed" || payload.ObjectAttributes.State == "merged" {
				e.closedBranch = payload.ObjectAttributes.SourceBranch
			}
		default:
			reply(w, http.StatusAccepted, "Ignored", nil)
			return
		}
		h.handle(w, e)
	}
}

// handle fetches the applications of the repository, and stops the sessions of a closed pull request
func (h *Handler) handle(w http.ResponseWriter, e event) {
	wanted := map[string]bool{}
	for _, remote := range e.remotes {
		if remote != "" {
			wanted[NormalizeRemote(remote)] = true
		}
	}
	names := []string{}
	for _, application := range h.applications.GetAll() {
		conf := application.GetConfiguration()
		if !wanted[NormalizeRemote(conf.Remote)] {
			continue
		}
		names = append(names, conf.Name)
		if e.closedBranch != "" {
			for _, session := range h.sessions.GetAllAliveApplicationSessions(conf.ID) {
				session.RLock()
				checkout := session.Checkout
				session.RUnlock()
				if checkout == e.closedBranch {
					session.LogInfo([]byte("Its pull request is closed: stopping"))
					session.SetKillReason(models.KillReasonStopped)
					h.mediator.DestroySession.Enqueue(session, nil)
				}
			}
		}
		// The queue takes one fetch at a time: the answer does not wait for it
		go func(application *models.Application) {
			if err := h.mediator.ApplicationFetch.Enqueue(application, true); err != nil {
				h.log.Errorf("[APP:%s] Fetch requested by a webhook: %s", conf.Name, err)
			}
		}(application)
	}
	// The templates of the repository look for their folders again
	if h.templates != nil {
		names = append(names, h.templates(func(remote string) bool { return wanted[NormalizeRemote(remote)] })...)
	}
	if len(names) == 0 {
		reply(w, http.StatusAccepted, "No application uses this repository", map[string]interface{}{"applications": names})
		return
	}
	h.log.Infof("Webhook: fetching %s", strings.Join(names, ", "))
	reply(w, http.StatusAccepted, "Ok", map[string]interface{}{"applications": names})
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPayload))
	if err != nil {
		reply(w, http.StatusRequestEntityTooLarge, "Payload too large", nil)
		return nil, false
	}
	return body, true
}

func reply(w http.ResponseWriter, status int, message string, result interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	body := map[string]interface{}{"message": message}
	if result != nil {
		body["result"] = result
	}
	json.NewEncoder(w).Encode(body)
}

var scpLike = regexp.MustCompile(`^(?:[^@/]+@)?([^:/]+):(.+)$`)

// NormalizeRemote turns the ways of writing a remote into one
// (git@github.com:acme/shop.git, https://github.com/acme/shop and ssh://git@github.com/acme/shop.git
// all become github.com/acme/shop); local paths stay as they are
func NormalizeRemote(remote string) string {
	r := strings.TrimSpace(remote)
	if i := strings.Index(r, "://"); i >= 0 {
		r = r[i+3:]
		if at := strings.Index(r, "@"); at >= 0 && at < strings.Index(r+"/", "/") {
			r = r[at+1:]
		}
		host, path, _ := strings.Cut(r, "/")
		if h, _, found := strings.Cut(host, ":"); found {
			host = h
		}
		r = strings.ToLower(host) + "/" + path
	} else if match := scpLike.FindStringSubmatch(r); match != nil && !strings.HasPrefix(r, "/") && !strings.Contains(match[1], "\\") {
		r = strings.ToLower(match[1]) + "/" + match[2]
	}
	r = strings.TrimSuffix(strings.TrimSuffix(r, "/"), ".git")
	return r
}
