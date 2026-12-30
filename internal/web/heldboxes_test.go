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

// heldKeeper keeps held Boxes as the machine control answers, with err, when set, the answer to a make or delete.
type heldKeeper struct {
	boxes []domain.Box
	err   error
	asked []string
}

func (k *heldKeeper) MakeBox(_ context.Context, owner domain.Person, name string) (domain.Box, error) {
	k.asked = append(k.asked, "make "+string(owner)+" "+name)
	if k.err != nil {
		return domain.Box{}, k.err
	}
	b := domain.Box{ID: 2, Key: domain.HeldBoxKey(2), Owner: owner, Name: domain.BoxName(name), Host: "m1", State: domain.HeldBoxCreating}
	k.boxes = append(k.boxes, b)
	return b, nil
}

func (k *heldKeeper) DeleteBox(_ context.Context, by domain.Person, ref string) error {
	k.asked = append(k.asked, "delete "+string(by)+" "+ref)
	return k.err
}

func (k *heldKeeper) AllBoxes(context.Context) ([]domain.Box, error) { return k.boxes, nil }

func heldServer(t *testing.T, k *heldKeeper) http.Handler {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User"}, Deps{BoxList: boxTasks, Machines: boxHosts{}, HeldBoxes: k})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func kaisBox() *heldKeeper {
	at := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	return &heldKeeper{boxes: []domain.Box{{ID: 1, Key: "box-1", Owner: "kai@example.com", Name: "api", Host: "m1", State: domain.HeldBoxRunning, CreatedAt: at}}}
}

func ask(h http.Handler, method, path, body, person string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-User", person)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

type heldJSON struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Owner string `json:"owner"`
	Task  int    `json:"task"`
	State string `json:"state"`
	Host  string `json:"host"`
	SSH   string `json:"ssh"`
}

func TestEveryoneSeesAHeldBoxInTheBoxesListBesideTheTaskBoxesWithNoTask(t *testing.T) {
	w := get(heldServer(t, kaisBox()), "/api/boxes", "", "Mia")
	var got struct{ Boxes []heldJSON }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Boxes) != 5 {
		t.Fatalf("status %d, boxes %+v: %s", w.Code, got.Boxes, w.Body)
	}
	want := heldJSON{ID: 1, Name: "api", Owner: "kai@example.com", State: "running", Host: "engine-03"}
	if got.Boxes[4] != want || got.Boxes[0].Owner != "kai@example.com" || got.Boxes[0].Task != 12 {
		t.Fatalf("listed %+v, want the task Boxes then %+v", got.Boxes, want)
	}
}

func TestMakingABoxAnswersItAsTheListShowsItOrOneSentenceWhyNot(t *testing.T) {
	k := kaisBox()
	w := ask(heldServer(t, k), http.MethodPost, "/api/boxes", `{"name":"web"}`, "kai@example.com")
	var got heldJSON
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Name != "web" || got.State != "starting" || got.Owner != "kai@example.com" {
		t.Fatalf("make: %d %s, want 201 with web starting", w.Code, w.Body)
	}
	for _, c := range []struct {
		err  error
		want string
	}{
		{domain.ErrExists, "You already have a Box named web."},
		{domain.BoxRefusal("this host has no free slot for Box web"), "this host has no free slot for Box web"},
	} {
		k.err = c.err
		w := ask(heldServer(t, k), http.MethodPost, "/api/boxes", `{"name":"web"}`, "kai@example.com")
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("make with %v: %d %s, want 409 %q", c.err, w.Code, w.Body, c.want)
		}
	}
	if w := ask(heldServer(t, k), http.MethodPost, "/api/boxes", `{"name":"web","repo":"acme/x"}`, "kai@example.com"); w.Code != http.StatusBadRequest {
		t.Errorf("a make with a field it does not know: %d", w.Code)
	}
}

func TestAMakeFromThePageShowsItsRefusalAsAToast(t *testing.T) {
	k := kaisBox()
	k.err = domain.BoxRefusal("this host has no free slot for Box web")
	r := httptest.NewRequest(http.MethodPost, "/api/boxes", strings.NewReader("name=web"))
	r.Header.Set("X-User", "kai@example.com")
	r.Header.Set("HX-Request", "true")
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	heldServer(t, k).ServeHTTP(w, r)
	if w.Code != http.StatusConflict || w.Header().Get("HX-Reswap") != "none" || !strings.Contains(w.Body.String(), "this host has no free slot for Box web") || !strings.Contains(w.Body.String(), "os-toast") {
		t.Fatalf("a refused make from the page: %d %v %s, want 409 with the sentence in a toast", w.Code, w.Header(), w.Body)
	}
	page := ask(heldServer(t, kaisBox()), http.MethodGet, "/boxes", "", "kai@example.com")
	if !strings.Contains(page.Body.String(), "os-toast-viewport") {
		t.Errorf("the Boxes page has no toast viewport for the refusal to show in")
	}
}

func TestOnlyTheOwnerDeletesAHeldBox(t *testing.T) {
	for _, c := range []struct {
		err  error
		code int
		want string
	}{
		{nil, http.StatusNoContent, ""},
		{domain.ErrNotBoxOwner, http.StatusForbidden, "Only the person who made this Box can change it."},
		{domain.ErrNotFound, http.StatusNotFound, ""},
	} {
		k := kaisBox()
		k.err = c.err
		w := ask(heldServer(t, k), http.MethodDelete, "/api/boxes/1", "", "ann@example.com")
		if w.Code != c.code || !strings.Contains(w.Body.String(), c.want) || k.asked[0] != "delete ann@example.com 1" {
			t.Errorf("delete answered %v: %d %s, asked %v, want %d %q", c.err, w.Code, w.Body, k.asked, c.code, c.want)
		}
	}
}

func TestTheBoxesPageOffersANewBoxAndADeleteToTheOwnerAlone(t *testing.T) {
	h := heldServer(t, kaisBox())
	mine := get(h, "/boxes", "text/html", "kai@example.com").Body.String()
	wantIn(t, "kai's Boxes page", mine, `hx-post="/api/boxes"`, `name="name"`, "New Box", `hx-delete="/api/boxes/1"`, ">api<")
	other := get(h, "/boxes", "text/html", "Mia").Body.String()
	wantIn(t, "Mia's Boxes page", other, "New Box", ">api<")
	if strings.Contains(other, `hx-delete="/api/boxes/1"`) {
		t.Error("Mia's page offers to delete kai's Box")
	}
}
