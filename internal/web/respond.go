package web

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"

	"github.com/a-h/templ"
)

func isHTMX(r *http.Request) bool { return r.Header.Get("HX-Request") == "true" }

// toastRefused answers a page's refused request with a toast that leaves the page as it is: the body holds the
// out-of-band toast only. A status htmxConfig does not swap goes as 422, so every refusal's toast shows.
func toastRefused(w http.ResponseWriter, r *http.Request, status int, msg string) {
	tone := refusalTone(status)
	if !swapped[status] {
		status = http.StatusUnprocessableEntity
	}
	w.Header().Set("HX-Reswap", "none")
	render(w, r, status, toastResponse(tone, msg))
}

type toastTone string

const (
	toastOK   toastTone = "ok"
	toastInfo toastTone = "info"
	toastWarn toastTone = "warn"
	toastBad  toastTone = "bad"
)

// toastGlyphs is the package Toast's own table from tone to glyph (GLYPH in its Toast.tsx).
var toastGlyphs = map[toastTone]string{toastOK: "status-ok", toastInfo: "circle-dot", toastWarn: "circle-alert", toastBad: "status-bad"}

// toastTime is how long a toast of the tone shows: a refusal or a failure, which has the warn or the bad tone, stays until
// the person closes it or the next toast replaces it, and anything else closes by itself after shown.
func toastTime(tone toastTone, shown string) string {
	if tone == toastWarn || tone == toastBad {
		return stayTime
	}
	return shown
}

// refusalTone is bad for a refusal the person cannot fix themselves, a missing permission or a server error, and warn
// for one they can, such as a bad name, an empty value, a value gone or a conflict.
func refusalTone(status int) toastTone {
	if status == http.StatusForbidden || status >= http.StatusInternalServerError {
		return toastBad
	}
	return toastWarn
}

// answeredHeader on a response says the portal worded this refusal itself, in a status the page swaps, so the page
// shows the portal's words and adds none of its own.
const answeredHeader = "Moor-Answered"

// swapped are the refusal statuses htmxConfig swaps, so a page shows what such a response carries.
var swapped = map[int]bool{http.StatusForbidden: true, http.StatusConflict: true, http.StatusUnprocessableEntity: true}

func render(w http.ResponseWriter, r *http.Request, status int, c templ.Component) {
	var buf bytes.Buffer
	if err := c.Render(r.Context(), &buf); err != nil {
		log.Printf("render %s: %v", r.URL.Path, err)
		http.Error(w, "the page could not be drawn", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if swapped[status] {
		w.Header().Set(answeredHeader, "1")
	}
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write json: %v", err)
	}
}

const msgServerError = "something went wrong, try again"

func serverError(w http.ResponseWriter, r *http.Request, err error) {
	log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
	http.Error(w, msgServerError, http.StatusInternalServerError)
}
