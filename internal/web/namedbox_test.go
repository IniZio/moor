package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func mainSteps(v runView) []stepView {
	if len(v.Boxes) == 0 {
		return nil
	}
	return v.Boxes[0].Steps
}

func (s *script) namedBox(after time.Duration, name string, state domain.BoxState, detail string) *script {
	return s.add(after, domain.KindBox, domain.BoxData{Name: name, State: state, Detail: detail})
}

func boxCall(h http.Handler, method, path, auth string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	r.Header.Set("Authorization", "Bearer "+auth)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestTheDeskStartsStopsAndListsItsBoxesByName(t *testing.T) {
	b := &fakeBoxes{token: "task.ok", reply: wire.BoxAnswer{Name: "web", Reach: "rootless@web", Tree: "/workspace", Box: wire.BoxStarted}}
	h := boxServer(t, b, "")
	w := boxCall(h, http.MethodPost, "/internal/tasks/7/boxes/web?fresh=1", "task.ok")
	var got wire.BoxAnswer
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || got != b.reply {
		t.Fatalf("start web: %d %s", w.Code, w.Body.String())
	}
	boxCall(h, http.MethodPost, "/internal/tasks/7/box", "task.ok")
	if !slices.Equal(b.names, []domain.BoxName{"web", domain.MainBox}) || !slices.Equal(b.fresh, []bool{true, false}) {
		t.Fatalf("starts asked for %q fresh %v, want a fresh web then main by the old route", b.names, b.fresh)
	}
	if w := boxCall(h, http.MethodDelete, "/internal/tasks/7/boxes/api", "task.ok"); w.Code != http.StatusOK || !slices.Equal(b.stopped, []domain.BoxName{"api"}) {
		t.Fatalf("stop api: %d %s, stopped %q", w.Code, w.Body.String(), b.stopped)
	}
	b.boxes = []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxReady}, {Name: "api", State: domain.BoxStopped}}
	w = boxCall(h, http.MethodGet, "/internal/tasks/7/boxes", "task.ok")
	if want := `{"boxes":[{"name":"main","state":"ready"},{"name":"api","state":"stopped"}]}`; w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != want {
		t.Fatalf("list: %d %s, want %s", w.Code, w.Body.String(), want)
	}
}

func TestABadBoxNameOrAnotherTasksTokenReachesNoBox(t *testing.T) {
	b := &fakeBoxes{token: "task.ok"}
	h := boxServer(t, b, "")
	for _, m := range []string{http.MethodPost, http.MethodDelete} {
		if w := boxCall(h, m, "/internal/tasks/7/boxes/Web", "task.ok"); w.Code != http.StatusBadRequest {
			t.Errorf("%s of a bad name: %d %s", m, w.Code, w.Body.String())
		}
	}
	for _, c := range [][2]string{{http.MethodPost, "/boxes/web"}, {http.MethodDelete, "/boxes/web"}, {http.MethodGet, "/boxes"}} {
		if w := boxCall(h, c[0], "/internal/tasks/7"+c[1], "task.other"); w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with another task's token: %d", c[0], c[1], w.Code)
		}
	}
	if len(b.asked) != 0 {
		t.Fatal("a bad name or another token reached the Boxes")
	}
}

func TestStoppingABoxTheTaskNeverMadeSaysSo(t *testing.T) {
	b := &fakeBoxes{token: "task.ok", err: fmt.Errorf("box of 7: %w: the task has no Box nope", domain.ErrBadBoxName)}
	w := boxCall(boxServer(t, b, ""), http.MethodDelete, "/internal/tasks/7/boxes/nope", "task.ok")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "the task has no Box nope") {
		t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
	b.err = errors.New("link down")
	if w := boxCall(boxServer(t, b, ""), http.MethodDelete, "/internal/tasks/7/boxes/web", "task.ok"); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("a stop cut short: %d %s", w.Code, w.Body.String())
	}
}

func TestExecOfABoxTheTaskNeverMadeStartsNothingAndAMadeOneIsAsked(t *testing.T) {
	b := &fakeBoxes{token: "task.ok", reply: wire.BoxAnswer{Name: "api", Reach: "rootless@api", Box: wire.BoxStarted}}
	b.boxes = []domain.NamedBox{{Name: "api", State: domain.BoxStopped}}
	h := boxServer(t, b, "")
	if w := boxCall(h, http.MethodGet, "/internal/tasks/7/boxes/web", "task.ok"); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "this task has no Box web") || len(b.names) != 0 {
		t.Fatalf("exec in web, never made: %d %s, starts %q", w.Code, w.Body.String(), b.names)
	}
	if w := boxCall(h, http.MethodGet, "/internal/tasks/7/boxes/api?fresh=1", "task.ok"); w.Code != http.StatusOK || !slices.Equal(b.names, []domain.BoxName{"api"}) || !slices.Equal(b.fresh, []bool{false}) {
		t.Fatalf("exec in the stopped api: %d %s, starts %q fresh %v", w.Code, w.Body.String(), b.names, b.fresh)
	}
	if w := boxCall(h, http.MethodGet, "/internal/tasks/7/boxes/main", "task.ok"); w.Code != http.StatusOK {
		t.Fatalf("exec in main: %d %s", w.Code, w.Body.String())
	}
}

func TestANamedBoxAskedOfAReplicaWithoutTheLinkHopsWithItsNameAndFresh(t *testing.T) {
	far := &fakeBoxes{reply: wire.BoxAnswer{Box: wire.BoxRunning}}
	holder := httptest.NewServer(boxServer(t, far, ""))
	defer holder.Close()
	near := &fakeBoxes{token: "task.ok"}
	h := boxServer(t, near, holder.URL)
	if w := boxCall(h, http.MethodPost, "/internal/tasks/7/boxes/web?fresh=1", "task.ok"); w.Code != http.StatusOK {
		t.Fatalf("start across a hop: %d %s", w.Code, w.Body.String())
	}
	if w := boxCall(h, http.MethodDelete, "/internal/tasks/7/boxes/api", "task.ok"); w.Code != http.StatusOK {
		t.Fatalf("stop across a hop: %d %s", w.Code, w.Body.String())
	}
	if len(near.asked) != 0 || !slices.Equal(far.names, []domain.BoxName{"web"}) || !slices.Equal(far.fresh, []bool{true}) || !slices.Equal(far.stopped, []domain.BoxName{"api"}) {
		t.Fatalf("the holder started %q fresh %v and stopped %q; this replica asked %d", far.names, far.fresh, far.stopped, len(near.asked))
	}
}

func TestEachBoxHasItsOwnLineWithTheNotesOfItsOwnStart(t *testing.T) {
	s := boxReady(lazyUp()).
		namedBox(sec(120), "web", domain.BoxStarting, "").note(sec(120), domain.PhaseWarm, "Started cold: a fresh Box").
		namedBox(sec(124), "web", domain.BoxReady, "")
	v := buildRun(taskIn("145", domain.Running), s.rows, start.Add(min2(5, 0)))
	if len(v.Boxes) != 2 || v.Boxes[0].Name != "main" || v.Boxes[1].Name != "web" {
		t.Fatalf("Boxes %+v, want main then web", v.Boxes)
	}
	if m := v.Boxes[0].Steps[0]; m.Name != "main · ready after 41s" || strings.Join(m.Log, "/") != warmLine {
		t.Errorf("main's line is %+v", m)
	}
	web := v.Boxes[1].Steps
	if len(web) != 1 || web[0].Name != "web · ready after 4s" || web[0].Mark != domain.GroupDone || strings.Join(web[0].Log, "/") != "Started cold: a fresh Box" {
		t.Errorf("web's steps are %+v", web)
	}
	if got := setupJSONOf(v); got == nil || got.Line != "make setup" {
		t.Errorf("the snapshot's setup is %+v", got)
	}
}
