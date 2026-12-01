package web

import (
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
	if len(v.Box) == 0 || v.Box[0].Name != "Box ready after 30s" || len(v.Box[0].Log) == 0 || v.Box[0].Log[0] != "Box started for: npm test" {
		t.Errorf("the Box line is %+v", v.Box)
	}
}
