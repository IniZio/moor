package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func (s *script) output(after time.Duration, version int, name string, rev int, file *domain.PublishedFile) *script {
	return s.add(after, domain.KindPublished, domain.PublishedData{
		Version: version, Output: name, Rev: rev, File: file, Line: "It went well.", EntryURL: "/results/" + string(s.id) + "/" + string(rune('0'+version)),
	})
}

// oneOutput is what a task that published r alone has.
func oneOutput(r resultView) []outputView {
	return []outputView{{Title: "Result page", Frame: "result-" + r.Name, Result: &r}}
}

func severalOutputs() runView {
	s := (&script{id: "142"}).setUp().output(min2(5, 0), 1, "report", 1, nil).output(min2(6, 0), 2, "cases", 1, nil).
		output(min2(7, 0), 3, "report", 2, nil).output(min2(8, 0), 4, "orders.csv", 1, &domain.PublishedFile{Path: "orders.csv", Size: 14200, Type: "text/csv"})
	v := buildRun(taskIn("142", domain.Done), s.rows, start.Add(time.Hour))
	v.Message.Mode = messageForm
	return v
}

func TestATaskWithSeveralOutputsShowsOneAtATime(t *testing.T) {
	v := severalOutputs()
	if len(v.Outputs) != 3 || v.result().Name != "v2" || v.tabLabel(partResult) != "Outputs 3" {
		t.Fatalf("outputs %+v, result %+v, tab %q", v.Outputs, v.result(), v.tabLabel(partResult))
	}
	v.AskedOutput = "cases"
	var out strings.Builder
	if err := resultPane(v).Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	html := out.String()
	for _, want := range []string{
		`data-output="" hidden>`, `data-output="cases">`, `data-output="orders.csv" hidden>`, `id="result-v2"`,
		`<h3 class="os-empty-state-title">orders.csv</h3><p class="os-empty-state-text">14 KB. It went well.</p>`, `placeholder="Comment on Report"`, `name="on" value="Cases v1"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("no %s in %s", want, html)
		}
	}
	if n := strings.Count(html, "<iframe"); n != 2 {
		t.Errorf("%d frames, want one each for the two pages and none for the file", n)
	}
}

func TestTheListOfWhatATaskMadeLinksEachOutput(t *testing.T) {
	var out strings.Builder
	if err := outputRows(severalOutputs()).Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`href="/tasks/142/result" data-output=""`, `href="/tasks/142/result?output=cases" data-output="cases"`, "opens first"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %s in %s", want, out.String())
		}
	}
}

func TestACommentOnAnOutputNamesItToTheAgent(t *testing.T) {
	for on, want := range map[string]string{"Cases v1": "On Cases v1: fix row two", "": "fix row two"} {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(url.Values{"text": {"fix row two"}, "on": {on}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("HX-Request", "true")
		if got, ok := typedText(httptest.NewRecorder(), r); !ok || got != want {
			t.Errorf("on %q: %q, %v", on, got, ok)
		}
	}
}

func TestByteSizesReadShort(t *testing.T) {
	for n, want := range map[int64]string{0: "0 bytes", 999: "999 bytes", 14200: "14 KB", 1500: "1.5 KB", 2000000: "2 MB"} {
		if got := byteSize(n); got != want {
			t.Errorf("%d = %q, want %q", n, got, want)
		}
	}
}
