package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// deskFiles is the results of a task whose publish gathers files, the first of which is the page and holds text.
type deskFiles struct {
	Results
	files     []string
	text      string
	published *int
}

func (d deskFiles) Gather(context.Context, domain.TaskID, string, string) (domain.ResultManifest, error) {
	m := domain.ResultManifest{Entry: d.files[0]}
	for _, p := range d.files {
		m.Files = append(m.Files, domain.ResultFile{Path: p, Size: 1, ContentType: "application/octet-stream"})
	}
	return m, nil
}

func (d deskFiles) Read(context.Context, domain.TaskID, domain.ResultFile, domain.BlobRange) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(d.text)), nil
}

func (d deskFiles) PublishFiles(context.Context, domain.TaskID, FilesResult) (ResultReceipt, error) {
	*d.published++
	return ResultReceipt{Version: 1, State: "running"}, nil
}

func (deskFiles) ResultWords(context.Context, domain.TaskID) (domain.ResultWords, error) {
	return nil, nil
}

func (deskFiles) PublishRules(context.Context, domain.TaskID) (string, error) {
	return domain.CaseTableRules(nil), nil
}

func (d deskFiles) Publish(context.Context, domain.TaskID, string, ResultInput) (ResultReceipt, error) {
	*d.published++
	return ResultReceipt{Version: 1, State: "running"}, nil
}

func TestAReportWhosePicturesOrFilmsAreNotPublishedWithItIsRefused(t *testing.T) {
	const tail = ", not among the published files: publish the folder that holds them\n"
	for name, c := range map[string]struct {
		text, want string
		files      []string
	}{
		"the report file alone": {"| a |\n| --- |\n| ![a](shots/a.png) ![b](./shots/b.png) |\n", "report.md shows shots/a.png, shots/b.png" + tail, []string{"report.md"}},
		"one of two":            {"![a](shots/a.png) ![b](shots/b.png)", "report.md shows shots/b.png" + tail, []string{"report.md", "shots/a.png"}},
		"more than three":       {"![](1.png) ![](2.png) ![](3.png) ![](4.png) ![](5.png) ![](1.png)", "report.md shows 1.png, 2.png, 3.png and 2 more" + tail, []string{"report.md"}},
		"films":                 {"[film](shots/run.webm)\n\n<video controls><source src=\"shots/run.mp4\"></video>", "report.md shows shots/run.webm, shots/run.mp4" + tail, []string{"report.md"}},
		"a picture as HTML":     {"<img alt='a > b' src='shots/a.png'>", "report.md shows shots/a.png" + tail, []string{"report.md"}},
		"a page in a folder":    {"![a](shots/a.png)", "sub/report.md shows shots/a.png" + tail, []string{"sub/report.md"}},
		"outside the folder":    {"![a](../shots/a.png)", "report.md shows ../shots/a.png" + tail, []string{"report.md"}},
	} {
		for _, summary := range []string{"", "All well"} {
			published := 0
			portal := publishPortal(t, deskFiles{files: c.files, text: c.text, published: &published}, true)
			text, isErr := callTool(t, portal, "publish", map[string]any{"path": "/share/report", "line": "ok", "summary": summary})
			if !isErr || text != c.want || published != 0 {
				t.Errorf("%s, summary %q: error %v, published %d, %q, want %q", name, summary, isErr, published, text, c.want)
			}
		}
	}
}

func TestAReportIsPublishedWhenEachPictureItNamesIsInTheFolderOrElsewhere(t *testing.T) {
	files := []string{"report.md", "shots/x.png", "shots/my shot.png", "shots/run.webm"}
	for name, c := range map[string]struct {
		text  string
		files []string
	}{
		"plain":                  {"![x](shots/x.png) [film](shots/run.webm)", files},
		"a dot path":             {"![x](./shots/x.png)", files},
		"a query and a fragment": {"![x](shots/x.png?raw=true) [film](shots/run.webm#t=3)", files},
		"a space as %20":         {"![x](shots/my%20shot.png)", files},
		"a space in brackets":    {"![x](<shots/my shot.png>)", files},
		"beside a nested page":   {"![x](../shots/x.png)", []string{"sub/report.md", "shots/x.png"}},
		"from the folder's root": {"![x](shots/x.png)", []string{"sub/report.md", "shots/x.png"}},
		"an absolute address":    {"![x](https://example.test/no.png) ![y](//example.test/no.png) ![z](/results/7/1/files/no.png)", files},
		"a data address":         {"![x](data:image/png;base64,AAAA)", files},
		"another version":        {"![x](../../1/files/no.png) [film](../../1/files/no.webm)", files},
		"an example in code":     {"`![x](no.png)`\n\n```\n<img src=\"no.png\">\n```\n\n<!-- ![x](no.png) <img src=\"no.png\"> -->", files},
		"a link that is no film": {"[log](log.md)", files},
	} {
		published := 0
		portal := publishPortal(t, deskFiles{files: c.files, text: c.text, published: &published}, true)
		text, isErr := callTool(t, portal, "publish", map[string]any{"path": "/share/report", "line": "ok"})
		if isErr || published != 1 {
			t.Errorf("%s: error %v, published %d, %q", name, isErr, published, text)
		}
	}
}

// The command sends a report's text alone, so each relative picture is missing. A portal that keeps no files takes it
// as it is: the folder the refusal asks for has nowhere to go there.
func TestAReportSentAloneByTheCommandIsRefusedForItsPicturesWhereAFolderCanBePublished(t *testing.T) {
	for name, c := range map[string]struct {
		body, want string
		store      bool
		code       int
	}{
		"a picture":           {`{"line":"ok","key":"k","markdown":true,"page":"![a](shots/a.png)"}`, "the report shows shots/a.png, not among the published files: publish the folder that holds them", true, http.StatusBadRequest},
		"a data picture":      {`{"line":"ok","key":"k","markdown":true,"page":"![a](data:image/png;base64,AAAA)"}`, "", true, http.StatusOK},
		"no store for a file": {`{"line":"ok","key":"k","markdown":true,"page":"![a](shots/a.png)"}`, "", false, http.StatusOK},
		"an HTML page":        {`{"line":"ok","key":"k","page":"<img src='shots/a.png'>"}`, "", true, http.StatusOK},
	} {
		published := 0
		portal := publishPortal(t, deskFiles{published: &published}, c.store)
		code, body := postResult(t, portal, c.body)
		if code != c.code || !strings.Contains(body, c.want) || (published == 1) != (c.code == http.StatusOK) {
			t.Errorf("%s: %d %q, published %d, want %d %q", name, code, body, published, c.code, c.want)
		}
	}
}

func postResult(t *testing.T, portal *httptest.Server, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, portal.URL+"/internal/tasks/7/results", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer task.seven")
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(b)
}
