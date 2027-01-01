package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// kaisBoxes are kai's Boxes a task may start in (api, made for shop-web, and web, asleep, made for none), kai's
// failed Box and mia's Box, which Home never offers kai.
func kaisBoxes() *heldKeeper {
	shop := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	return &heldKeeper{boxes: []domain.Box{
		{ID: 1, Key: "box-1", Owner: "kai@example.com", Name: "api", Host: "m1", Repo: shop, State: domain.HeldBoxRunning, Task: "41"},
		{ID: 2, Key: "box-2", Owner: "kai@example.com", Name: "web", Host: "m1", State: domain.HeldBoxAsleep},
		{ID: 3, Key: "box-3", Owner: "kai@example.com", Name: "old", Host: "m1", State: domain.HeldBoxFailed},
		{ID: 4, Key: "box-4", Owner: "mia@example.com", Name: "theirs", Host: "m1", Repo: shop, State: domain.HeldBoxRunning},
	}}
}

// homeServer serves Home to the people in k, with shop-web to start on and no task yet.
func homeServer(t *testing.T, k *heldKeeper) http.Handler {
	t.Helper()
	deps := savedTaskDeps()
	deps.BoxList, deps.Machines, deps.HeldBoxes = boxTasks, boxHosts{}, k
	h, err := New(Config{UserHeader: "X-User"}, deps)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestHomeOffersTheReadersOwnRunningAndAsleepBoxesBesideANewBox(t *testing.T) {
	page := get(homeServer(t, kaisBoxes()), "/", "text/html", "kai@example.com").Body.String()
	at := strings.Index(page, `id="sf-box"`)
	if at < 0 {
		t.Fatalf("Home offers no Box choice:\n%s", page)
	}
	pick := page[at : at+strings.Index(page[at:], "</select>")]
	wantIn(t, "the Box choice", pick, `name="box"`, `<option value="">New Box</option>`, `<option value="api">Box api</option>`, `<option value="web">Box web, asleep</option>`)
	for _, not := range []string{"old", "theirs"} {
		if strings.Contains(pick, `value="`+not+`"`) {
			t.Errorf("the Box choice offers Box %s:\n%s", not, pick)
		}
	}
}

func TestHomeOffersNoBoxChoiceToAPersonWithNoHeldBox(t *testing.T) {
	page := get(homeServer(t, kaisBoxes()), "/", "text/html", "lee@example.com").Body.String()
	if !strings.Contains(page, `id="rpick"`) || strings.Contains(page, `id="sf-box"`) {
		t.Errorf("a person with no Box: want the repository picker and no Box choice")
	}
}

func TestPickingABoxOnHomeSendsItWithWaitAndFillsTheRepositoryItWasMadeFor(t *testing.T) {
	h := repoServer(t, kaisBoxes())
	made := get(h, "/api/repositories/pick?hero=1&box=api", "", "kai@example.com").Body.String()
	wantIn(t, "a pick of Box api", made, `name="box" value="api"`, `name="repository" value="github.com/example-org/shop-web"`, `name="wait" value="1"`, "disabled")
	bare := get(h, "/api/repositories/pick?hero=1&box=web", "", "kai@example.com").Body.String()
	if !strings.Contains(bare, `name="wait" value="1"`) || strings.Contains(bare, "disabled") || strings.Contains(bare, `name="repository"`) {
		t.Errorf("a pick of Box web, made for no repository: want wait and an open repository picker:\n%s", bare)
	}
	for _, q := range []string{"box=", "box=theirs"} {
		if got := get(h, "/api/repositories/pick?hero=1&"+q, "", "kai@example.com"); got.Code != http.StatusOK || strings.Contains(got.Body.String(), `name="wait"`) {
			t.Errorf("%s: %d, want a new Box with no wait:\n%s", q, got.Code, got.Body)
		}
	}
}
