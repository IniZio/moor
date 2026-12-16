package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// MaxPageBytes caps one published page. A page is one file, so its screenshots travel inside it.
const MaxPageBytes = 8 << 20

// ResultInput is one call of the desk's publish tool: the page, the one line that says how it went, the optional
// summary, and the key of that run of the tool. The same key sent again is the same publish, so a call the tool
// repeats after a failure makes no second version.
type ResultInput struct {
	Line    string `json:"line"`
	Summary string `json:"summary,omitempty"`
	Page    string `json:"page"`
	Key     string `json:"key"`
	// Path, in place of Page, publishes the folder or file at Path on the desk's share as the publish tool of the MCP
	// server does, its Entry the page to open; so the files a page links, pictures among them, are published too.
	Path  string `json:"path,omitempty"`
	Entry string `json:"entry,omitempty"`
	// Markdown says Page is a markdown report, which the portal draws as a page with its own style; with no Summary it
	// is the summary too, and Report says so once it is.
	Markdown bool `json:"markdown,omitempty"`
	Report   bool `json:"-"`
	// Withdraw lists earlier versions this one takes back: their pages are deleted and answer 410 Gone.
	Withdraw []domain.Withdrawal `json:"withdraw,omitempty"`
}

// ResultReceipt is what a publish made: the version, where its page is served and the state the task is in.
type ResultReceipt struct {
	Version int    `json:"version"`
	URL     string `json:"url"`
	State   string `json:"state"`
}

// Results takes the pages the desk publishes and serves them. Publish fails with domain.ErrBadToken for a token that
// is not the task's task-scope token.
type Results interface {
	Publish(ctx context.Context, id domain.TaskID, token string, in ResultInput) (ResultReceipt, error)
	Page(ctx context.Context, id domain.TaskID, version int) (domain.ResultPage, error)
	// Grant is the path segment that lets anyone with the address read the files of a version, for a while.
	Grant(id domain.TaskID, version int) string
	// File is the file at path of a version, domain.ErrBadToken when grant is not a live one for that version.
	File(ctx context.Context, id domain.TaskID, version int, grant, path string) (domain.ResultFile, error)
	Read(ctx context.Context, id domain.TaskID, f domain.ResultFile, part domain.BlobRange) (io.ReadCloser, error)
	// Gather lists the files at path on a running task's desk, puts those the blob store lacks in it, and gives their
	// manifest with entry as its page. It runs on the replica that holds the task's link.
	Gather(ctx context.Context, id domain.TaskID, path, entry string) (domain.ResultManifest, error)
	// PublishFiles makes a version of files Gather put in the blob store. The same files, line and summary again are
	// the same version until the review turn is sent.
	PublishFiles(ctx context.Context, id domain.TaskID, in FilesResult) (ResultReceipt, error)
}

// FilesResult is one call of the publish tool: the files' manifest, the one line, the optional summary and the
// versions it withdraws.
type FilesResult struct {
	Line     string
	Summary  string
	Manifest domain.ResultManifest
	// Report says Summary is the text of the manifest's markdown entry.
	Report   bool `json:",omitempty"`
	Withdraw []domain.Withdrawal
}

// resultRoutes serves the publish route, which the desk calls with its task's token and no person, and the pages,
// which a signed-in person reads.
func (s *server) resultRoutes(r chi.Router) {
	if s.deps.Results == nil {
		return
	}
	r.Post("/internal/tasks/{id}/results", s.publishResult)
	if s.deps.Terms != nil {
		r.With(s.replica).Post("/internal/results/{id}/gather", s.local(s.gatherHere))
	}
	r.Get("/files/{id}/{n}/{grant}/*", s.resultFile)
	r.Group(func(r chi.Router) {
		r.Use(s.person)
		r.With(s.onTask(seeTask)).Get("/results/{id}/{n}", s.resultPage)
		r.With(s.onTask(seeTask)).Get("/results/{id}/{n}/files/*", s.resultOpen)
	})
}

// maxPublishBody leaves room for the page's escapes in the JSON around it.
const maxPublishBody = 3 * MaxPageBytes

func (s *server) publishResult(w http.ResponseWriter, r *http.Request) {
	var in ResultInput
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPublishBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "the page is over its size cap", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "the body is not a result: line, summary, page and key", http.StatusBadRequest)
		return
	}
	in, status, msg := prepareResult(in)
	if status != 0 {
		http.Error(w, msg, status)
		return
	}
	if in.Markdown && s.deps.FileResults {
		if msg := missingPictures(in.Page, "the report", domain.ResultManifest{}); msg != "" {
			http.Error(w, msg, http.StatusBadRequest)
			return
		}
	}
	if in.Path != "" {
		s.publishFolderResult(w, r, in)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(noDeadline)
	got, err := s.deps.Results.Publish(r.Context(), domain.TaskID(chi.URLParam(r, "id")), bearer(r), in)
	if err != nil {
		resultError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

// publishFolderResult is publishResult for a path on the desk's share, which ends where the publish tool of the MCP
// server does, in publishFolder. An upload runs as long as the files take, past the server's timeouts.
func (s *server) publishFolderResult(w http.ResponseWriter, r *http.Request, in ResultInput) {
	id := domain.TaskID(chi.URLParam(r, "id"))
	if s.deps.TaskTokens == nil || !s.deps.TaskTokens.VerifyTask(id, bearer(r)) {
		resultError(w, r, domain.ErrBadToken)
		return
	}
	rc := http.NewResponseController(w)
	_, _ = rc.SetReadDeadline(noDeadline), rc.SetWriteDeadline(noDeadline)
	got, _, why, err := s.publishFolder(r.Context(), id, folderPublish{
		Path: in.Path, Entry: in.Entry, Line: strings.TrimSpace(in.Line), Summary: in.Summary, Withdraw: in.Withdraw,
	}, func(_ string, do func()) { do() })
	switch {
	case why != "":
		http.Error(w, strings.TrimSpace(why), http.StatusConflict)
	case err != nil:
		resultError(w, r, err)
	default:
		writeJSON(w, http.StatusOK, got)
	}
}

// maxLine caps the one line of a result, which the pull request comment and the Run page show whole.
const maxLine = 500

// checkResult says how a result is wrong, or gives status 0.
func checkResult(in ResultInput) (status int, msg string) {
	switch {
	case len(in.Page) > MaxPageBytes:
		return http.StatusRequestEntityTooLarge, "the page is over its size cap of " + strconv.Itoa(MaxPageBytes) + " bytes"
	case in.Path != "" && in.Page != "":
		return http.StatusBadRequest, "a result is a page or a path to publish, not both"
	case in.Path == "" && in.Page == "" || strings.TrimSpace(in.Line) == "":
		return http.StatusBadRequest, "a result needs a page and one line that says how it went"
	case len(in.Line) > maxLine || strings.ContainsAny(in.Line, "\r\n"):
		return http.StatusBadRequest, "the line is one line of at most " + strconv.Itoa(maxLine) + " bytes"
	}
	if msg := checkNotes(in.Summary, in.Withdraw); msg != "" {
		return http.StatusBadRequest, msg
	}
	return 0, ""
}

// prepareResult checks a result and, for a markdown report, makes it what the portal keeps: the page drawn as HTML, and
// with no summary the report's own text as the summary, which the task service cuts to what it keeps. Status 0 says
// it is a result.
func prepareResult(in ResultInput) (out ResultInput, status int, msg string) {
	if status, msg := checkResult(in); status != 0 {
		return in, status, msg
	}
	switch {
	case !in.Markdown:
		return in, 0, ""
	case in.Path != "":
		return in, http.StatusBadRequest, "a markdown page is sent in the call; a path names its own entry"
	case in.Summary == "":
		if msg := checkReport(in.Page, "the report"); msg != "" {
			return in, http.StatusBadRequest, msg
		}
		in.Summary, in.Report = in.Page, true
	}
	in.Page = string(reportHTML([]byte(in.Page)))
	return in, 0, ""
}

// checkReport says how a markdown report is faulty as a page, or gives "": folds that do not balance, a blocked row
// that lacks its parts. Its size is the page's own, checked by the caller.
func checkReport(text, name string) string {
	if _, err := domain.CleanReport(text); errors.Is(err, domain.ErrSummaryFolds) || errors.Is(err, domain.ErrSummaryBlocked) {
		return name + ": " + err.Error()
	}
	return ""
}

// checkNotes says how a result's summary or withdrawals are wrong, or gives "".
func checkNotes(summary string, withdraw []domain.Withdrawal) string {
	if len(summary) > domain.MaxSummaryBytes {
		return "the summary is " + strconv.Itoa(len(summary)) + " bytes, over the cap of " + strconv.Itoa(domain.MaxSummaryBytes)
	}
	if _, err := domain.CleanSummary(summary); errors.Is(err, domain.ErrSummaryFolds) || errors.Is(err, domain.ErrSummaryBlocked) {
		return err.Error()
	}
	for _, w := range withdraw {
		if strings.TrimSpace(w.Reason) == "" || len(w.Reason) > maxLine || strings.ContainsAny(w.Reason, "\r\n") {
			return "withdrawing version " + strconv.Itoa(w.Version) + " needs one line of at most " + strconv.Itoa(maxLine) + " bytes that says why"
		}
	}
	return ""
}

func resultError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrBadToken):
		http.Error(w, "this route takes the task's own token", http.StatusUnauthorized)
	case errors.Is(err, task.ErrBadInput):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, domain.ErrRefused):
		http.Error(w, "the task cannot take a result now: "+err.Error(), http.StatusConflict)
	case errors.Is(err, domain.ErrNotFound):
		http.Error(w, "no such task", http.StatusNotFound)
	default:
		serverError(w, r, err)
	}
}

// pageSandbox lets a page run its own scripts and nothing else. It has no origin of its own to reach the portal's
// cookies or routes with, and no network to send what it reads to.
const pageSandbox = "sandbox allow-scripts allow-popups; default-src 'none'; img-src data: blob:; media-src data: blob:; " +
	"font-src data:; style-src 'unsafe-inline'; script-src 'unsafe-inline'; base-uri 'none'; form-action 'none'"

// filesSandbox is pageSandbox for a page published as files: it may also load images, media, stylesheets and scripts
// from prefix, the address of its own version's files and nothing else. A script loads as far as an inline one runs.
// With no public address it loads none.
func filesSandbox(public, prefix string) string {
	if public == "" {
		return pageSandbox
	}
	prefix = " " + public + prefix
	return strings.NewReplacer("img-src data: blob:", "img-src data: blob:"+prefix, "media-src data: blob:", "media-src data: blob:"+prefix,
		"style-src 'unsafe-inline'", "style-src 'unsafe-inline'"+prefix, "script-src 'unsafe-inline'", "script-src 'unsafe-inline'"+prefix).Replace(pageSandbox)
}

// policySource is the scheme, host and path of an http or https address, or empty for any other.
func policySource(address string) string {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.ContainsAny(u.Host, "; ,'") {
		return ""
	}
	return u.Scheme + "://" + u.Host + strings.TrimRight(u.EscapedPath(), "/")
}

// version reads the version in the path, or answers 404 and gives false.
func version(w http.ResponseWriter, r *http.Request) (int, bool) {
	n, err := strconv.Atoi(chi.URLParam(r, "n"))
	if err != nil || strings.HasPrefix(chi.URLParam(r, "n"), "+") {
		http.NotFound(w, r)
		return 0, false
	}
	return n, true
}

// pageError answers a read of a version's page or file that failed, and gives false; true when err is nil.
func pageError(w http.ResponseWriter, r *http.Request, err error) bool {
	var gone *domain.WithdrawnError
	switch {
	case err == nil:
		return true
	case errors.As(err, &gone):
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, fmt.Sprintf("Version %d was withdrawn by version %d: %s", gone.Version, gone.By, gone.Reason), http.StatusGone)
	case errors.Is(err, domain.ErrNotFound):
		http.NotFound(w, r)
	case errors.Is(err, domain.ErrBadToken):
		http.Error(w, "this address has expired or was not made by this portal: open the result from its task again", http.StatusForbidden)
	default:
		serverError(w, r, err)
	}
	return false
}

// resultPage serves a page kept inline, or sends a person to the address that serves a page published as files.
// That address needs no cookie, so the files a sandboxed page links load from it as they are written. A sign-in in
// front of the portal must let /files through: the page has no origin, so the browser sends it no cookie either.
func (s *server) resultPage(w http.ResponseWriter, r *http.Request) {
	n, ok := version(w, r)
	if !ok {
		return
	}
	id := domain.TaskID(chi.URLParam(r, "id"))
	page, err := s.deps.Results.Page(r.Context(), id, n)
	if !pageError(w, r, err) {
		return
	}
	if page.Manifest != nil {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, filesPrefix(id, n, s.deps.Results.Grant(id, n))+escapePath(page.Manifest.Entry), http.StatusSeeOther)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", pageSandbox)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(page.Inline)
}

// resultOpen sends a signed-in person to a file of a version, at the address that serves it without a cookie. The pull
// request comment links the files of a result here, since it cannot hold a grant that lapses. A version that keeps its
// page inline has no files, so it sends the person to the page.
func (s *server) resultOpen(w http.ResponseWriter, r *http.Request) {
	n, ok := version(w, r)
	if !ok {
		return
	}
	id := domain.TaskID(chi.URLParam(r, "id"))
	page, err := s.deps.Results.Page(r.Context(), id, n)
	if !pageError(w, r, err) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if page.Manifest == nil {
		http.Redirect(w, r, "/results/"+url.PathEscape(string(id))+"/"+strconv.Itoa(n), http.StatusSeeOther)
		return
	}
	parts := strings.SplitN(r.URL.EscapedPath(), "/", 6)
	name, err := url.PathUnescape(parts[len(parts)-1])
	if _, held := page.Manifest.File(name); err != nil || len(parts) < 6 || !held {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, filesPrefix(id, n, s.deps.Results.Grant(id, n))+escapePath(name), http.StatusSeeOther)
}

func filesPrefix(id domain.TaskID, n int, grant string) string {
	return "/files/" + url.PathEscape(string(id)) + "/" + strconv.Itoa(n) + "/" + url.PathEscape(grant) + "/"
}

// resultFile streams one file of a version, or the part of it a Range header asks for, to anyone holding a live grant.
func (s *server) resultFile(w http.ResponseWriter, r *http.Request) {
	n, ok := version(w, r)
	if !ok {
		return
	}
	id, grant := domain.TaskID(chi.URLParam(r, "id")), chi.URLParam(r, "grant")
	// The router hands the path on decoded, or as sent when the request spells it its own way, so read it as sent.
	parts := strings.SplitN(r.URL.EscapedPath(), "/", 6)
	path, err := url.PathUnescape(parts[len(parts)-1])
	if err != nil || len(parts) < 6 {
		http.NotFound(w, r)
		return
	}
	f, err := s.deps.Results.File(r.Context(), id, n, grant, path)
	if !pageError(w, r, err) {
		return
	}
	if isMarkdown(f.Path) && f.Size <= maxReportDraw {
		s.serveReport(w, r, id, f, filesSandbox(s.public, filesPrefix(id, n, grant)))
		return
	}
	part, status := byteRange(r.Header.Get("Range"), f.Size)
	h := w.Header()
	h.Set("Accept-Ranges", "bytes")
	if status == http.StatusRequestedRangeNotSatisfiable {
		h.Set("Content-Range", "bytes */"+strconv.FormatInt(f.Size, 10))
		http.Error(w, "the range is past the end of the file", status)
		return
	}
	body, err := s.deps.Results.Read(r.Context(), id, f, part)
	if !pageError(w, r, err) {
		return
	}
	defer func() { _ = body.Close() }()
	h.Set("Content-Type", f.ContentType)
	h.Set("Content-Security-Policy", filesSandbox(s.public, filesPrefix(id, n, grant)))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "private, max-age=3600")
	h.Set("ETag", `"`+f.Sum.String()+`"`)
	length := f.Size
	if status == http.StatusPartialContent {
		length = part.Length
		h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", part.Offset, part.Offset+part.Length-1, f.Size))
	}
	h.Set("Content-Length", strconv.FormatInt(length, 10))
	w.WriteHeader(status)
	_, _ = io.Copy(w, body)
}

// maxReportDraw is the largest markdown file the portal draws as a page; a larger one is served as the text it is.
const maxReportDraw = 4 << 20

// isMarkdown says the file at p is markdown by its name.
func isMarkdown(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".md", ".markdown":
		return true
	}
	return false
}

// serveReport draws the markdown file f as a page, under the policy the version's files are served with, so the
// pictures it names by a relative path load from the same prefix.
func (s *server) serveReport(w http.ResponseWriter, r *http.Request, id domain.TaskID, f domain.ResultFile, policy string) {
	body, err := s.deps.Results.Read(r.Context(), id, f, domain.BlobRange{})
	if !pageError(w, r, err) {
		return
	}
	defer func() { _ = body.Close() }()
	md, err := io.ReadAll(io.LimitReader(body, maxReportDraw+1))
	if err != nil {
		serverError(w, r, err)
		return
	}
	page := reportHTML(md)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", policy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "private, max-age=3600")
	h.Set("ETag", `"`+f.Sum.String()+`-page"`)
	h.Set("Content-Length", strconv.Itoa(len(page)))
	_, _ = w.Write(page)
}

// byteRange reads a Range header of one range over size bytes. A header it does not read, or one of several ranges,
// gets the whole file, as RFC 9110 lets a server do.
func byteRange(header string, size int64) (domain.BlobRange, int) {
	first, last, ok := rangeSpec(header)
	switch {
	case !ok || size == 0:
		return domain.BlobRange{}, http.StatusOK
	case first < 0:
		first, last = size-min(last, size), size-1
	case last < 0 || last >= size:
		last = size - 1
	}
	if first >= size {
		return domain.BlobRange{}, http.StatusRequestedRangeNotSatisfiable
	}
	return domain.BlobRange{Offset: first, Length: last - first + 1}, http.StatusPartialContent
}

// rangeSpec reads a Range header of one range. first is -1 for the last last bytes, and last is -1 for an open end.
func rangeSpec(header string) (first, last int64, ok bool) {
	spec, unit := strings.CutPrefix(header, "bytes=")
	a, b, dash := strings.Cut(strings.TrimSpace(spec), "-")
	first, last = rangeNumber(a), rangeNumber(b)
	ok = unit && dash && first >= -1 && last >= -1 && (first >= 0 || last >= 0) && (first < 0 || last < 0 || first <= last)
	return first, last, ok
}

// rangeNumber is the number s holds, -1 for none and -2 for anything else.
func rangeNumber(s string) int64 {
	if s == "" {
		return -1
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return -2
	}
	return n
}
