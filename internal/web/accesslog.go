package web

import (
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5/middleware"
)

// grantMarker stands in the logs for the grant in a result file's address, which reads the version while it lasts.
const grantMarker = "{grant}"

// requestLog writes one line to out for each request, with no grant in it.
func requestLog(out io.Writer) func(http.Handler) http.Handler {
	return middleware.RequestLogger(grantless{&middleware.DefaultLogFormatter{Logger: log.New(out, "", log.LstdFlags)}})
}

type grantless struct{ middleware.LogFormatter }

func (g grantless) NewLogEntry(r *http.Request) middleware.LogEntry {
	if logged := loggedPath(r.URL.EscapedPath()); logged != r.URL.EscapedPath() {
		shown := *r
		shown.RequestURI = logged
		r = &shown
	}
	return g.LogFormatter.NewLogEntry(r)
}

// loggedPath is path with the grant of a result file's address, /results/{id}/{n}/{grant}/..., put as grantMarker.
func loggedPath(path string) string {
	parts := strings.SplitN(path, "/", 6)
	if len(parts) < 6 || parts[0] != "" || parts[1] != "results" {
		return path
	}
	parts[4] = grantMarker
	return strings.Join(parts, "/")
}
