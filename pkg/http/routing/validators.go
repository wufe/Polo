package routing

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/wufe/polo/pkg/auth"
	"github.com/wufe/polo/pkg/models"
)

// A page that carries the helper is cached by the browser as long as the application says,
// but it is checked again every time (no-cache), with validators of Polo's: the application's
// own (its ETag, else its Last-Modified) and the version of the helper in the page, as one
// ETag, W/"polo-<version>-<the application's validator, in hex>". A browser that asks with the
// ETag of this helper asks the application with its own validator, and gets its 304: nothing
// is sent again. One with the ETag of another helper (an earlier Polo, another session) asks
// for the page whole, and gets the helper of now.

// helperVersion names the helper a page of the session carries: Polo's helper (its files change
// with each build of the client), for that session, where it sits
func (h *Handler) helperVersion(session *models.Session) string {
	sum := sha256.Sum256([]byte(h.static.GetSessionHelperContent() + "\x00" + session.UUID + "\x00" + string(session.GetConfiguration().Helper.Position)))
	return hex.EncodeToString(sum[:6])
}

// helperETag is the ETag of a page that carries the helper of that version, made of the
// application's validator in header; "" when the application gives none
func helperETag(version string, header http.Header) string {
	validator := ""
	if etag := header.Get("ETag"); etag != "" {
		validator = "e" + etag
	} else if modified := header.Get("Last-Modified"); modified != "" {
		validator = "m" + modified
	}
	if validator == "" {
		return ""
	}
	return `W/"polo-` + version + "-" + hex.EncodeToString([]byte(validator)) + `"`
}

// applicationConditions turns the conditions of a browser asking for a page that gets the
// helper into the application's: its validator back, when the browser's copy carries the helper
// of that version; none otherwise, so that the page comes whole
func applicationConditions(version string, header http.Header) {
	asked := header.Get("If-None-Match")
	header.Del("If-None-Match")
	header.Del("If-Modified-Since")
	prefix := `W/"polo-` + version + "-"
	for _, tag := range strings.Split(asked, ",") {
		tag = strings.TrimSpace(tag)
		if !strings.HasPrefix(tag, prefix) || !strings.HasSuffix(tag, `"`) {
			continue
		}
		raw, err := hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(tag, prefix), `"`))
		if err != nil || len(raw) < 2 {
			continue
		}
		switch raw[0] {
		case 'e':
			header.Set("If-None-Match", string(raw[1:]))
		case 'm':
			header.Set("If-Modified-Since", string(raw[1:]))
		}
		return
	}
}

// helperValidators gives a page that carries the helper (or the 304 that confirms one) Polo's
// validators in place of the application's, and has the browser check it every time
func (h *Handler) helperValidators(header http.Header, version string, session *models.Session) {
	etag := helperETag(version, header)
	header.Del("ETag")
	header.Del("Last-Modified")
	if etag != "" {
		header.Set("ETag", etag)
	}
	if application, checkout := SessionPlace(session); !h.anonymousMay(application, checkout, auth.Use) {
		header.Set("Cache-Control", "private, no-cache")
	} else {
		header.Set("Cache-Control", "no-cache")
	}
}
