package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

type boxesOf []domain.BoxedTask

func (b boxesOf) BoxTasks(_ context.Context, sight domain.Sight, _ time.Time) ([]domain.BoxedTask, error) {
	var out []domain.BoxedTask
	for _, t := range b {
		if sight.Sees(t.Task.Repo) {
			out = append(out, t)
		}
	}
	return out, nil
}

type boxHosts struct{ MachineService }

func (boxHosts) Machines(context.Context) ([]domain.Machine, error) {
	return []domain.Machine{{ID: "m1", Name: "engine-03"}}, nil
}

func boxRowOf(seq int64, name string, state domain.BoxState) domain.EventRow {
	data, _ := json.Marshal(domain.BoxData{Name: name, State: state})
	return domain.EventRow{Seq: seq, Kind: domain.KindBox, Data: data}
}

func boxedTask(id, repo, prompt string, state domain.State, rows ...domain.EventRow) domain.BoxedTask {
	return domain.BoxedTask{Task: domain.Task{
		ID: domain.TaskID(id), Repo: domain.Repo{Host: "forge.example", Path: domain.RepoPath(repo)}, Prompt: prompt,
		StartedBy: "kai@example.com", State: state, Runner: "m1",
	}, Rows: rows}
}

// Newest task first, as the store reads them: 12 runs a main Box and an asleep ui Box, 9 ended with its Box asleep, 8 is
// of a repository the person does not see, and 7 ended with its Box closed.
var boxTasks = boxesOf{
	boxedTask("12", "acme/shop", "Fix the cart\nand more", domain.Running, boxRowOf(1, "", domain.BoxReady), boxRowOf(2, "ui", domain.BoxAsleep)),
	boxedTask("9", "acme/api", "Rotate keys", domain.Done, boxRowOf(1, "", domain.BoxAsleep)),
	boxedTask("8", "acme/secret", "Audit", domain.Running, boxRowOf(1, "", domain.BoxReady)),
	boxedTask("7", "acme/shop", "Old", domain.Done, boxRowOf(1, "", domain.BoxStopped)),
}

func boxesServer(t *testing.T) http.Handler {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User"}, Deps{BoxList: boxTasks, Machines: boxHosts{}})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

type apiBox struct {
	Name      string `json:"name"`
	Task      int    `json:"task"`
	Title     string `json:"title"`
	StartedBy string `json:"started_by"`
	State     string `json:"state"`
	Host      string `json:"host"`
	SSH       string `json:"ssh"`
}

func TestTheBoxesApiListsTheBoxesOfTheRepositoriesAPersonSeesAndNoOthers(t *testing.T) {
	s := &server{deps: Deps{BoxList: boxTasks, Machines: boxHosts{}}}
	sight := domain.SightOf(domain.Reach{Repos: []domain.RepoAccess{
		{Repo: domain.Repo{Host: "forge.example", Path: "acme/shop"}}, {Repo: domain.Repo{Host: "forge.example", Path: "acme/api"}},
	}, FetchedAt: start}, "forge", start)
	req := httptest.NewRequest(http.MethodGet, "/api/boxes", nil)
	req = req.WithContext(context.WithValue(context.WithValue(req.Context(), personKey{}, domain.Person("kai@example.com")), sightKey{}, sight))
	w := httptest.NewRecorder()
	s.listBoxesSeen(w, req)
	var got struct{ Boxes []apiBox }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	want := []apiBox{
		{"t12", 12, "Fix the cart", "kai@example.com", "running", "engine-03", "t12.moor"},
		{"t12-ui", 12, "Fix the cart", "kai@example.com", "asleep", "engine-03", "t12-ui.moor"},
		{"t9", 9, "Rotate keys", "kai@example.com", "asleep", "engine-03", "t9.moor"},
	}
	if len(got.Boxes) != len(want) {
		t.Fatalf("listed %+v, want %+v", got.Boxes, want)
	}
	for i := range want {
		if got.Boxes[i] != want[i] {
			t.Errorf("box %d = %+v, want %+v", i, got.Boxes[i], want[i])
		}
	}
}

func TestTheBoxesApiOfAServiceSeesEveryRepository(t *testing.T) {
	w := get(boxesServer(t), "/api/boxes", "", "Mia")
	var got struct{ Boxes []apiBox }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Boxes) != 4 {
		t.Fatalf("status %d, boxes %+v: %s", w.Code, got.Boxes, w.Body)
	}
}

func TestTheBoxesPageHasARowForEachBoxWithItsLinksAndItsSshLine(t *testing.T) {
	body := get(boxesServer(t), "/boxes", "text/html", "Mia").Body.String()
	wantIn(t, "the Boxes page", body,
		"To get in from your terminal: moor ssh-config, then ssh &lt;name&gt;.moor",
		`href="/tasks/12"`, "Fix the cart", `href="/tasks/9"`, "Rotate keys", "engine-03", "kai",
		`href="/tasks/12/box?box=main"`, `href="/tasks/12/screen?box=main"`, "ssh t12.moor",
		"running", "asleep", " · A reply in its thread wakes it.",
		`href="/boxes"`)
	if n := strings.Count(body, "To get in from your terminal"); n != 1 {
		t.Errorf("the line for the terminal shows %d times, want once", n)
	}
	for _, not := range []string{"ssh t12-ui.moor", "ssh t9.moor", `href="/tasks/12/box?box=ui"`, `href="/tasks/9/box?box=main"`, "closed"} {
		if strings.Contains(body, not) {
			t.Errorf("the page has %q, which only a running Box offers or a closed one shows", not)
		}
	}
}

func TestAnAsleepBoxRowSaysWhatWakesItAndNotThatItIsAsleepAgain(t *testing.T) {
	body := get(boxesServer(t), "/boxes", "text/html", "Mia").Body.String()
	if strings.Contains(body, "Box ui is asleep") {
		t.Error("the row of the asleep Box repeats its state in the sentence")
	}
	if !strings.Contains(body, "A reply in its thread wakes it.") {
		t.Error("the row of the asleep Box does not say what wakes it")
	}
}

func TestTheBoxesPageWithNoBoxSaysABoxAppearsWhenATaskStartsOne(t *testing.T) {
	h, err := New(Config{UserHeader: "X-User"}, Deps{BoxList: boxesOf{}, Machines: boxHosts{}})
	if err != nil {
		t.Fatal(err)
	}
	body := get(h, "/boxes", "text/html", "Mia").Body.String()
	wantIn(t, "the empty Boxes page", body, "A Box appears here when a task starts one.")
	if strings.Contains(body, "To get in from your terminal") {
		t.Error("the page with no Box tells how to get in")
	}
}
