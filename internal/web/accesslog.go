package web

import (
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5/middleware"
)

// signatureMarker stands in the logs for the query of a result file's address, whose signature reads the file while it
// lasts.
const signatureMarker = "{signature}"

// requestLog writes one line to out for each request, with no signature in it.
func requestLog(out io.Writer) func(http.Handler) http.Handler {
	return middleware.RequestLogger(grantless{&middleware.DefaultLogFormatter{Logger: log.New(out, "", log.LstdFlags)}})
}

type grantless struct{ middleware.LogFormatter }

func (g grantless) NewLogEntry(r *http.Request) middleware.LogEntry {
	if logged := loggedURI(r.RequestURI); logged != r.RequestURI {
		shown := *r
		shown.RequestURI = logged
		r = &shown
	}
	return g.LogFormatter.NewLogEntry(r)
}

// loggedURI is uri with the query of a result file's address, /files/{id}/{n}/{path}?exp=...&sig=..., put as
// signatureMarker.
func loggedURI(uri string) string {
	p, _, query := strings.Cut(uri, "?")
	if !query || !strings.HasPrefix(p, "/files/") {
		return uri
	}
	return p + "?" + signatureMarker
}
