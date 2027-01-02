package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

type publishArgs struct {
	Path     string              `json:"path" jsonschema:"a folder below /share, or one file there; every file in the folder is published"`
	Entry    string              `json:"entry,omitempty" jsonschema:"the page a reader opens, a path inside the folder: an .html page or a .md report, which is drawn as the result page with a default style; index.html when not given, or the file itself"`
	Name     string              `json:"name,omitempty" jsonschema:"which output this is, such as cases or orders.csv, when the task makes more than one thing; the same name again makes its next version; left out, it is the main output, the one published first, which opens first and is what the task answers with"`
	Line     string              `json:"line" jsonschema:"one line, under 500 bytes, that says how it went"`
	Summary  string              `json:"summary,omitempty" jsonschema:"for an .html page, a short text shown with the result, at most 6000 bytes; leave it empty for a .md report, or for a page with an index.md beside it, from which moor then reads the case table"`
	Withdraw []domain.Withdrawal `json:"withdraw,omitempty" jsonschema:"earlier versions this one takes back, each with one line that says why"`
}

type gatherAsk struct {
	Path  string `json:"path"`
	Entry string `json:"entry,omitempty"`
}

// publishCommand is the command that publishes a Markdown report or one self-contained page, on a desk where the tool cannot read the files.
const publishCommand = `publish <report.md | page.html> --verdict "<one line, under 500 bytes, saying how it went>" [--summary <file.md>] [--withdraw <version> --reason "<why>"]`

const (
	needsLine = "a result needs one line, under 500 bytes, that says how it went\n"
	rolling   = "the portal is being updated and the replica that reaches this task's desk cannot read its files yet. Call publish again in a minute.\n"
)

// addPublish tells the agent what its task publishes in the tool's description: the outputs the task declares, each with
// its type and the rules of its columns, or else its result words in the rules of a report's case tables. Rules it
// cannot read are logged and the defaults shown, since a publish is checked against the task's own, whose refusal lists
// them.
func (t taskScope) addPublish(ctx context.Context, s *server, m *mcp.Server) {
	rules, err := s.deps.Results.PublishRules(ctx, t.task)
	if err != nil {
		log.Printf("the publish rules of task %s: %v", t.task, err)
		rules = domain.CaseTableRules(nil)
	}
	mcp.AddTool(m, &mcp.Tool{Name: "publish", Description: "Publish this task's result: a folder below /share holding a page and the files it links " +
		"(screenshots, recordings), or one file: at most 256 files, each at most 5 GiB. Each call makes the next version; the same files and line again give the same version. " +
		"The first publish is the main output: the task answers with it and ends on it, except a task in a chat thread, which goes on and waits for the next message. Publish anything else a person should open by itself after it, each with its own name. " +
		rules},
		func(ctx context.Context, req *mcp.CallToolRequest, in publishArgs) (*mcp.CallToolResult, any, error) {
			return t.publish(ctx, s, req, in)
		})
}

func (t taskScope) publish(ctx context.Context, s *server, req *mcp.CallToolRequest, in publishArgs) (*mcp.CallToolResult, any, error) {
	line := strings.TrimSpace(in.Line)
	if line == "" || len(line) > maxLine || strings.ContainsAny(line, "\r\n") {
		return toolRefusal(needsLine), nil, nil
	}
	if msg := checkNotes(in.Summary, in.Withdraw); msg != "" {
		return toolRefusal(msg + "\n"), nil, nil
	}
	call := folderPublish{Name: in.Name, Path: in.Path, Entry: in.Entry, Line: line, Summary: in.Summary, Withdraw: in.Withdraw}
	got, n, why, err := s.publishFolder(ctx, t.task, call, func(what string, do func()) {
		tellWhile(ctx, req, cmp.Or(s.cfg.BoxProgress, 15*time.Second), what, do)
	})
	if why != "" {
		return toolRefusal(why), nil, nil
	}
	if errors.Is(err, task.ErrBadInput) {
		return toolRefusal(err.Error() + "\n"), nil, nil
	}
	if res, err := toolRefusalOf(err, "publish"); res != nil || err != nil {
		return res, nil, err
	}
	files := fmt.Sprintf("%d files", n)
	if n == 1 {
		files = "1 file"
	}
	return toolText(fmt.Sprintf("Published %s, %s: %s\nThe task is %s.\n", got.what(), files, got.URL, got.State)), nil, nil
}

// folderPublish is a publish of the folder or file at Path on the task's desk share, with Entry the page to open.
type folderPublish struct {
	Name, Path, Entry, Line, Summary string
	Withdraw                         []domain.Withdrawal
}

// deskPath is Path as the desk knows it: a path that is not absolute is below /share.
func (f folderPublish) deskPath() string {
	if strings.HasPrefix(f.Path, "/") {
		return f.Path
	}
	return "/share/" + f.Path
}

// publishFolder makes the next version of a task's result from the files at a path on its desk: it has the files put
// in the blob store, then publishes their manifest. A task that waits for the tasks it started is refused before any
// upload, as its other tools are. The publish tool and the publish command both end here. while
// runs the upload and then the post, which waits out a source that is down, so a caller can tell its reader what is
// under way. A refusal of the files is why, a sentence for the
// agent; any other failure is err, and files is the count the version holds.
func (s *server) publishFolder(ctx context.Context, id domain.TaskID, in folderPublish, while func(what string, do func())) (got ResultReceipt, files int, why string, err error) {
	t, err := s.deps.Tasks.Load(ctx, id)
	if err != nil {
		return ResultReceipt{}, 0, "", fmt.Errorf("read task %s: %w", id, err)
	}
	if t.WaitsForStarted() {
		return ResultReceipt{}, 0, startsWaitRefusal, nil
	}
	var m domain.ResultManifest
	while("uploading "+in.deskPath(), func() { m, why, err = s.gather(ctx, id, gatherAsk{Path: in.deskPath(), Entry: in.Entry}) })
	if why != "" || err != nil {
		return ResultReceipt{}, 0, why, err
	}
	call := FilesResult{Output: in.Name, Line: in.Line, Summary: in.Summary, Manifest: m, Withdraw: in.Withdraw}
	if report := reportOf(m, in.Summary == ""); report != "" {
		text, why, err := s.reportText(ctx, id, m, report, in.Summary == "")
		if why != "" || err != nil {
			return ResultReceipt{}, 0, why, err
		}
		if in.Summary == "" {
			call.Summary, call.Report = text, strings.TrimSpace(text) != ""
		}
	}
	while("publishing "+in.deskPath(), func() { got, err = s.deps.Results.PublishFiles(ctx, id, call) })
	return got, len(m.Files), "", err
}

// reportOf names the markdown report of m: its entry, or the index.md beside an HTML entry when the publish gives no
// summary (kept), so a page made for people still has its case table read. "" is none.
func reportOf(m domain.ResultManifest, kept bool) string {
	if domain.IsMarkdown(m.Entry) {
		return m.Entry
	}
	beside := path.Join(path.Dir(m.Entry), "index.md")
	if _, ok := m.File(beside); ok && kept {
		return beside
	}
	return ""
}

// reportText reads the markdown report of m at name, which is the text kept of a publish that gives no summary. One the
// portal does not draw (over maxReportDraw) is no report and keeps none. why says how it is faulty as a page, or
// as the text kept when kept is set.
func (s *server) reportText(ctx context.Context, id domain.TaskID, m domain.ResultManifest, name string, kept bool) (text, why string, err error) {
	f, _ := m.File(name)
	if f.Size > maxReportDraw {
		return "", "", nil
	}
	body, err := s.deps.Results.Read(ctx, id, f, domain.BlobRange{})
	if err != nil {
		return "", "", fmt.Errorf("read the report %s: %w", name, err)
	}
	defer func() { _ = body.Close() }()
	b, err := io.ReadAll(io.LimitReader(body, maxReportDraw))
	if err != nil {
		return "", "", fmt.Errorf("read the report %s: %w", name, err)
	}
	msg := missingPictures(string(reportHTML(b, nil)), name, m)
	if kept {
		msg = cmp.Or(checkReport(string(b), name), msg)
	}
	if msg != "" {
		return "", msg + "\n", nil
	}
	return string(b), "", nil
}

func (s *server) gather(ctx context.Context, id domain.TaskID, a gatherAsk) (domain.ResultManifest, string, error) {
	body, err := json.Marshal(a)
	if err != nil {
		return domain.ResultManifest{}, "", fmt.Errorf("write the gather ask: %w", err)
	}
	path := "/internal/results/" + string(id) + "/gather"
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, path, nil)
	r.ContentLength = int64(len(body))
	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", string(id))
	r = r.WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc))
	w := httptest.NewRecorder()
	s.awaitLink(w, r, id, boxAsk{body: body, path: path, here: s.gatherHere})
	if w.Code == http.StatusOK {
		var m domain.ResultManifest
		if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
			return m, "", fmt.Errorf("read the gathered files: %w", err)
		}
		return m, "", nil
	}
	var e struct{ Error string }
	switch {
	case json.Unmarshal(w.Body.Bytes(), &e) == nil && e.Error != "":
		return domain.ResultManifest{}, cutLine(strings.TrimSuffix(e.Error, askAgain)+"\n", w.Code == http.StatusServiceUnavailable, "Call publish again.\n"), nil
	case w.Code == http.StatusNotFound:
		return domain.ResultManifest{}, rolling, nil
	}
	return domain.ResultManifest{}, strings.TrimSpace(w.Body.String()) + "\n", nil
}

// gatherHere gathers the files of a publish. An upload runs as long as the files take, past the server's timeouts.
func (s *server) gatherHere(w http.ResponseWriter, r *http.Request, id domain.TaskID) {
	rc := http.NewResponseController(w)
	_, _ = rc.SetReadDeadline(noDeadline), rc.SetWriteDeadline(noDeadline)
	var a gatherAsk
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&a); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "read the gather ask: " + err.Error()})
		return
	}
	m, err := s.deps.Results.Gather(r.Context(), id, a.Path, a.Entry)
	var refused *wire.Error
	switch {
	case errors.As(err, &refused) && refused.Code == wire.CodeRefused:
		writeJSON(w, http.StatusConflict, map[string]string{"error": refused.Msg})
	case errors.Is(err, domain.ErrNoBlobStore):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "this portal has no blob store for published files, so publish a report or one self-contained page with: " + publishCommand})
	case errors.Is(err, domain.ErrOldRunner):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "this task's runner is a release older and cannot read the desk's files, so publish a report or one self-contained page with: " + publishCommand})
	case errors.Is(err, domain.ErrRefused):
		writeJSON(w, http.StatusConflict, map[string]string{"error": strings.TrimPrefix(err.Error(), domain.ErrRefused.Error()+": ")})
	case err != nil:
		s.boxError(w, r, id, err)
	default:
		writeJSON(w, http.StatusOK, m)
	}
}
