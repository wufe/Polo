package rest

import (
	"net/http"

	"github.com/julienschmidt/httprouter"
	"github.com/wufe/polo/pkg/auth"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/storage"
)

// maxBackgroundExits is how many ends of the background commands of an application the list
// gives, the newest
const maxBackgroundExits = 100

// RegisterBackgroundExits serves how the commands left running for the sessions (fire_and_forget)
// went wrong, with their last lines (models.BackgroundExit, kept for logs.exit_retention days):
// who may read the logs of their application (and checkout) reads them
func (h *Handler) RegisterBackgroundExits(exits *storage.BackgroundExits) {
	h.Router.GET("/_polo_/api/application/:name/exits", h.getBackgroundExits(exits))
	h.Router.GET("/_polo_/api/exits/:id", h.getBackgroundExit(exits))
}

// BackgroundExitSummary is an end as the list gives it: its lines left out, how many it has
// (GET /_polo_/api/exits/:id gives them)
type BackgroundExitSummary struct {
	models.BackgroundExit
	Lines     *struct{} `json:"lines,omitempty"`
	LineCount int       `json:"lineCount"`
}

// getBackgroundExits lists those of an application, newest first (?session=<uuid>: of one of its
// sessions)
func (h *Handler) getBackgroundExits(exits *storage.BackgroundExits) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		write := h.r.Write(w)
		application := p.ByName("name")
		list, err := exits.List(application, r.URL.Query().Get("session"), maxBackgroundExits)
		if err != nil {
			write(h.r.ServerError(err.Error()))
			return
		}
		summaries := []BackgroundExitSummary{}
		for _, exit := range list {
			if auth.Can(r, exit.Application, exit.Checkout, auth.Logs) {
				summaries = append(summaries, BackgroundExitSummary{BackgroundExit: *exit, LineCount: len(exit.Lines)})
			}
		}
		if len(summaries) == 0 && !auth.Can(r, application, "", auth.Logs) {
			h.notAllowed(w, r, "only who may read the logs of the application reads how its commands ended")
			return
		}
		write(h.r.Ok(summaries))
	}
}

func (h *Handler) getBackgroundExit(exits *storage.BackgroundExits) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		write := h.r.Write(w)
		exit, err := exits.Get(p.ByName("id"))
		if err != nil {
			write(h.r.ServerError(err.Error()))
			return
		}
		if exit == nil {
			write(h.r.NotFound())
			return
		}
		if !auth.Can(r, exit.Application, exit.Checkout, auth.Logs) {
			h.notAllowed(w, r, "only who may read the logs of the application reads how its commands ended")
			return
		}
		write(h.r.Ok(exit))
	}
}
