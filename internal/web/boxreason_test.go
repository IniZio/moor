package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheDesksBoxStartCarriesTheCommandOnOneShortLine(t *testing.T) {
	b := &fakeBoxes{token: "task.ok"}
	h := boxServer(t, b, "")
	for _, body := range []string{`{"reason":"npm test"}`, `{"reason":"npm\n\ttest\u0007"}`, "", `{"reason":"` + strings.Repeat("é", 300) + `"}`} {
		r := httptest.NewRequest(http.MethodPost, "/internal/tasks/7/box", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer task.ok")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%q: %d %s", body, w.Code, w.Body.String())
		}
	}
	if want := []string{"npm test", "npm test", "", strings.Repeat("é", 120)}; !slices.Equal(b.reasons, want) {
		t.Errorf("reasons %q, want %q", b.reasons, want)
	}
}

func TestTheBoxLineSaysWhichCommandStartedTheBox(t *testing.T) {
	s := lazyUp().box(sec(60), domain.BoxStarting, "npm test").box(sec(90), domain.BoxReady, "")
	v := buildRun(taskIn("145", domain.Running), s.rows, start.Add(min2(3, 0)))
	if len(v.Boxes) != 1 || v.Boxes[0].Steps[0].Name != "Box ready after 30s" || startedFor(v.Boxes[0]) != "Box started for: npm test" {
		t.Errorf("the Box line is %+v", v.Boxes)
	}
}

func TestEachNamedBoxSaysWhichCommandStartedIt(t *testing.T) {
	s := lazyUp().box(sec(60), domain.BoxStarting, "npm test").box(sec(90), domain.BoxReady, "").
		namedBox(sec(100), "api", domain.BoxStarting, "box start api").namedBox(sec(110), "api", domain.BoxReady, "")
	v := buildRun(taskIn("145", domain.Running), s.rows, start.Add(min2(3, 0)))
	var got []string
	for _, b := range v.Boxes {
		got = append(got, b.Name+": "+startedFor(b))
	}
	if want := []string{"main: Box started for: npm test", "api: Box started for: box start api"}; !slices.Equal(got, want) {
		t.Errorf("the Box lines say %q, want %q", got, want)
	}
}

func TestTheBoxReasonIsEscapedOnceOnThePage(t *testing.T) {
	reason := startReason("box start api; echo \"exit=$?\" && a < b")
	s := lazyUp().box(sec(60), domain.BoxStarting, reason).box(sec(90), domain.BoxReady, "")
	v := buildRun(taskIn("145", domain.Running), s.rows, start.Add(min2(3, 0)))
	var html strings.Builder
	if err := agentPane(v, partOf(t, v, "agent")).Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	if want := "Box started for: box start api; echo &#34;exit=$?&#34; &amp;&amp; a &lt; b<"; !strings.Contains(html.String(), want) {
		t.Errorf("the page has no %q in %s", want, html.String())
	}
}

func startedFor(b boxView) string {
	if len(b.Steps) == 0 || len(b.Steps[0].Log) == 0 {
		return ""
	}
	return b.Steps[0].Log[0]
}
