// Command gitserver is the git server of the push test: git http-backend behind net/http/cgi on LISTEN, or port 80, serving
// the bare repositories under /srv/git. A request without the Basic credential EXPECT_AUTH names gets 401, so a
// push that passes proves the proxy added it. REPO_AUTH lines, "owner/name.git credential", override it per repository.
// While /tmp/late holds a duration, such as 2s, each request waits that long first, as a slow forge does.
package main

import (
	"cmp"
	"log"
	"net/http"
	"net/http/cgi"
	"os"
	"strings"
	"time"
)

func main() {
	want := os.Getenv("EXPECT_AUTH")
	repoAuth := map[string]string{}
	for _, line := range strings.Split(os.Getenv("REPO_AUTH"), "\n") {
		if repo, auth, ok := strings.Cut(line, " "); ok {
			repoAuth["/"+repo+"/"] = auth
		}
	}
	backend := &cgi.Handler{
		Path: "/usr/bin/git", Args: []string{"http-backend"},
		Env: []string{"GIT_PROJECT_ROOT=/srv/git", "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=task"},
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.Printf("request method=%s path=%s", r.Method, r.URL.Path)
		if late, err := os.ReadFile("/tmp/late"); err == nil {
			d, _ := time.ParseDuration(strings.TrimSpace(string(late)))
			time.Sleep(d)
		}
		if r.Header.Get("Authorization") != authFor(r.URL.Path, repoAuth, want) {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "no credential", http.StatusUnauthorized)
			return
		}
		r = r.Clone(r.Context())
		r.ContentLength, r.TransferEncoding = -1, nil
		cw := &countingWriter{ResponseWriter: w}
		backend.ServeHTTP(cw, r)
		log.Printf("served method=%s path=%s bytes=%d", r.Method, r.URL.Path, cw.n)
	})
	log.Fatal((&http.Server{Addr: cmp.Or(os.Getenv("LISTEN"), ":80"), Handler: h, ReadHeaderTimeout: 5 * time.Second}).ListenAndServe())
}

func authFor(path string, repoAuth map[string]string, fallback string) string {
	for prefix, auth := range repoAuth {
		if strings.HasPrefix(path, prefix) {
			return auth
		}
	}
	return fallback
}

// countingWriter counts the body bytes a response sent, which the git cache test sums from the log.
type countingWriter struct {
	http.ResponseWriter
	n int
}

func (w *countingWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	w.n += n
	return n, err //nolint:wrapcheck // the cgi handler reads the writer's own error
}
