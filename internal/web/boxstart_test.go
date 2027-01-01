package web

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// boxStarts answers a start in a Box as the machine control does: mia's Box api, or the error err when set, and keeps
// the hosts it was asked to take Boxes on.
type boxStarts struct {
	err   error
	state domain.HeldBoxState
	// busy is the task working in Box api, which a start that does not wait is refused for.
	busy  domain.TaskID
	taken []domain.RunnerID
}

func (b *boxStarts) BoxToStartIn(_ context.Context, by domain.Person, ref string, wait bool) (domain.Box, error) {
	if b.err != nil {
		return domain.Box{}, b.err
	}
	if b.busy != "" && !wait {
		return domain.Box{}, domain.BoxRefusal("Box api has task " + string(b.busy) + " working in it. Start this task with wait and it starts when that one ends, or start it in another Box.")
	}
	if ref != "api" && ref != "3" {
		return domain.Box{}, fmt.Errorf("box %q: %w", ref, domain.ErrNotFound)
	}
	box := domain.Box{ID: 3, Key: domain.HeldBoxKey(3), Owner: by, Name: "api", Host: "m1", State: cmp.Or(b.state, domain.HeldBoxRunning), Task: b.busy}
	if box.State == domain.HeldBoxCreating {
		return box, box.Claimable(by, wait) //nolint:wrapcheck // a test double
	}
	return box, nil
}

func (b *boxStarts) TakeBoxes(_ context.Context, host domain.RunnerID) {
	b.taken = append(b.taken, host)
}

func boxStartRig(starts *boxStarts) *personRig {
	g := newPersonRig()
	g.tune = func(_ *Config, d *Deps) { d.BoxStarts = starts }
	return g
}

func TestAStartThatNamesABoxQueuesTheTaskInItTakesItAtOnceAndNamesIt(t *testing.T) {
	starts := &boxStarts{}
	g := boxStartRig(starts)
	srv := g.portal(t)
	code, body := status(t, http.MethodPost, srv.URL, "mia.session", "/api/tasks", `{"repository":"example-org/shop-web","prompt":"go","box":"api"}`)
	var got struct {
		Task struct{ ID string }
		Box  string
	}
	if code != http.StatusCreated || json.Unmarshal([]byte(body), &got) != nil || got.Box != "api" {
		t.Fatalf("%d %s, want the task made and the Box named", code, body)
	}
	if task, err := g.mem.Load(context.Background(), domain.TaskID(got.Task.ID)); err != nil || task.InBox != domain.HeldBoxKey(3) {
		t.Errorf("task %s is in Box %q, %v, want box-3", got.Task.ID, task.InBox, err)
	}
	if !slices.Equal(starts.taken, []domain.RunnerID{"m1"}) {
		t.Errorf("took Boxes on %v, want m1 at once", starts.taken)
	}
	text, isErr := asPerson(t, srv, "mia.session", "task_start", map[string]any{"repository": "example-org/shop-web", "prompt": "go", "box": "api"})
	if isErr || text != "task 42 is queued on example-org/shop-web in Box api\n" {
		t.Errorf("the tool said %v %q, want the task in Box api", isErr, text)
	}
}

func TestAStartInAnAsleepBoxQueuesTheTaskInItAndNamesIt(t *testing.T) {
	starts := &boxStarts{state: domain.HeldBoxAsleep}
	srv := boxStartRig(starts).portal(t)
	code, body := status(t, http.MethodPost, srv.URL, "mia.session", "/api/tasks", `{"repository":"example-org/shop-web","prompt":"go","box":"api"}`)
	var got struct{ Box string }
	if code != http.StatusCreated || json.Unmarshal([]byte(body), &got) != nil || got.Box != "api" || len(starts.taken) != 1 {
		t.Fatalf("%d %s, taken on %v, want the task made in Box api and taken at once", code, body, starts.taken)
	}
}

func TestAStartInABoxTheCallerCannotUseIsRefusedWithTheSentenceAndMakesNoTask(t *testing.T) {
	busy := domain.BoxRefusal("Box api has task 41 working in it. Start this task with wait and it starts when that one ends, or start it in another Box.")
	for _, c := range []struct {
		err  error
		ref  string
		code int
		want string
	}{
		{busy, "api", http.StatusConflict, string(busy)},
		{fmt.Errorf("claim Box box-3: %w", domain.ErrNotBoxOwner), "3", http.StatusForbidden, "Only the person who made this Box can change it."},
		{nil, "web", http.StatusNotFound, "You have no Box named web."},
	} {
		starts := &boxStarts{err: c.err}
		g := boxStartRig(starts)
		srv := g.portal(t)
		code, body := status(t, http.MethodPost, srv.URL, "mia.session", "/api/tasks", `{"repository":"example-org/shop-web","prompt":"go","box":"`+c.ref+`"}`)
		var sent struct{ Error string }
		_ = json.Unmarshal([]byte(body), &sent)
		if code != c.code || sent.Error != c.want {
			t.Errorf("box %s: %d %q, want %d %q", c.ref, code, sent.Error, c.code, c.want)
		}
		text, isErr := asPerson(t, srv, "mia.session", "task_start", map[string]any{"repository": "example-org/shop-web", "prompt": "go", "box": c.ref})
		if !isErr || text != c.want+"\n" {
			t.Errorf("the tool, box %s: %v %q, want %q", c.ref, isErr, text, c.want)
		}
		if n := len(g.mem.Tasks()); n != 0 || len(starts.taken) != 0 {
			t.Errorf("box %s: a refused start made %d tasks and took Boxes on %v", c.ref, n, starts.taken)
		}
	}
}

func TestAStartThatNamesABoxOnAPortalWithNoneIsRefused(t *testing.T) {
	g := newPersonRig()
	code, body := status(t, http.MethodPost, g.portal(t).URL, "mia.session", "/api/tasks", `{"repository":"example-org/shop-web","prompt":"go","box":"api"}`)
	if code != http.StatusNotFound || len(g.mem.Tasks()) != 0 {
		t.Errorf("%d %s with %d tasks, want refused and none made", code, body, len(g.mem.Tasks()))
	}
}

func TestAStartThatWaitsInABusyBoxQueuesTheTaskAndSaysWhichTaskItWaitsBehind(t *testing.T) {
	starts := &boxStarts{busy: "41"}
	g := boxStartRig(starts)
	srv := g.portal(t)
	const refused = "Box api has task 41 working in it. Start this task with wait and it starts when that one ends, or start it in another Box."
	code, body := status(t, http.MethodPost, srv.URL, "mia.session", "/api/tasks", `{"repository":"example-org/shop-web","prompt":"go","box":"api"}`)
	if code != http.StatusConflict || !strings.Contains(body, refused) {
		t.Fatalf("a start with no wait: %d %s, want the refusal %q", code, body, refused)
	}
	code, body = status(t, http.MethodPost, srv.URL, "mia.session", "/api/tasks", `{"repository":"example-org/shop-web","prompt":"go","box":"api","wait":true}`)
	var got struct {
		Task        struct{ ID string }
		Box         string
		WaitsBehind string `json:"waits_behind"`
	}
	if code != http.StatusCreated || json.Unmarshal([]byte(body), &got) != nil || got.Box != "api" || got.WaitsBehind != "41" {
		t.Fatalf("%d %s, want the task made in Box api, waiting behind 41", code, body)
	}
	if task, err := g.mem.Load(context.Background(), domain.TaskID(got.Task.ID)); err != nil || task.InBox != domain.HeldBoxKey(3) {
		t.Errorf("task %s is in Box %q, %v, want box-3", got.Task.ID, task.InBox, err)
	}
	text, isErr := asPerson(t, srv, "mia.session", "task_start", map[string]any{"repository": "example-org/shop-web", "prompt": "go", "box": "api", "wait": true})
	if isErr || text != "task 42 is queued on example-org/shop-web in Box api, behind task 41\n" {
		t.Errorf("the tool said %v %q, want the task waiting behind task 41", isErr, text)
	}
	text, isErr = asPerson(t, srv, "mia.session", "task_start", map[string]any{"repository": "example-org/shop-web", "prompt": "go", "box": "api"})
	if !isErr || text != refused+"\n" {
		t.Errorf("the tool with no wait said %v %q, want %q", isErr, text, refused)
	}
}

func TestTheNewTaskFormInABusyBoxQueuesTheTaskAndRedirectsToIt(t *testing.T) {
	g := boxStartRig(&boxStarts{busy: "41"})
	srv := g.portal(t)
	form := url.Values{"repository": {"example-org/shop-web"}, "prompt": {"go"}, "box": {"api"}, "wait": {"1"}}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/tasks", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer mia.session")
	req.Header.Set("HX-Request", "true")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	tasks := g.mem.Tasks()
	if resp.StatusCode != http.StatusOK || len(tasks) != 1 || resp.Header.Get("HX-Redirect") != "/tasks/"+string(tasks[0].ID) {
		t.Fatalf("%d redirect %q with %d tasks, want the task made and a redirect to it", resp.StatusCode, resp.Header.Get("HX-Redirect"), len(tasks))
	}
	if tasks[0].InBox != domain.HeldBoxKey(3) {
		t.Errorf("task is in Box %q, want box-3", tasks[0].InBox)
	}
}

func TestAStartThatWaitsWithNoBoxIsRefusedWithOneSentenceAndMakesNoTask(t *testing.T) {
	g := boxStartRig(&boxStarts{})
	srv := g.portal(t)
	const want = "Wait is for a Box that has a task in it: name that Box with box, or leave wait out."
	code, body := status(t, http.MethodPost, srv.URL, "mia.session", "/api/tasks", `{"repository":"example-org/shop-web","prompt":"go","wait":true}`)
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, want) {
		t.Errorf("%d %s, want refused with %q", code, body, want)
	}
	text, isErr := asPerson(t, srv, "mia.session", "task_start", map[string]any{"repository": "example-org/shop-web", "prompt": "go", "wait": true})
	if !isErr || text != want+"\n" || len(g.mem.Tasks()) != 0 {
		t.Errorf("the tool said %v %q with %d tasks, want %q and none", isErr, text, len(g.mem.Tasks()), want)
	}
}

func TestAStartThatWaitsInABoxBeingMadeQueuesTheTaskAndSaysItWaitsForTheBox(t *testing.T) {
	g := boxStartRig(&boxStarts{state: domain.HeldBoxCreating})
	srv := g.portal(t)
	const refused = "Box api is still being made. Start this task with wait and it starts when the Box is ready."
	code, body := status(t, http.MethodPost, srv.URL, "mia.session", "/api/tasks", `{"repository":"example-org/shop-web","prompt":"go","box":"api"}`)
	if code != http.StatusConflict || !strings.Contains(body, refused) || len(g.mem.Tasks()) != 0 {
		t.Fatalf("a start with no wait: %d %s with %d tasks, want the refusal %q and none made", code, body, len(g.mem.Tasks()), refused)
	}
	code, body = status(t, http.MethodPost, srv.URL, "mia.session", "/api/tasks", `{"repository":"example-org/shop-web","prompt":"go","box":"api","wait":true}`)
	var got struct {
		Task        struct{ ID string }
		Box         string
		WaitsBehind string `json:"waits_behind"`
		WaitsForBox bool   `json:"waits_for_box"`
	}
	if code != http.StatusCreated || json.Unmarshal([]byte(body), &got) != nil || got.Box != "api" || got.WaitsBehind != "" || !got.WaitsForBox {
		t.Fatalf("%d %s, want the task made in Box api, waiting for the Box and behind no task", code, body)
	}
	if task, err := g.mem.Load(context.Background(), domain.TaskID(got.Task.ID)); err != nil || task.InBox != domain.HeldBoxKey(3) || task.State != domain.Queued {
		t.Errorf("task %s is %s in Box %q, %v, want queued in box-3", got.Task.ID, task.State, task.InBox, err)
	}
	text, isErr := asPerson(t, srv, "mia.session", "task_start", map[string]any{"repository": "example-org/shop-web", "prompt": "go", "box": "api", "wait": true})
	if isErr || text != "task 42 is queued on example-org/shop-web in Box api, waiting for the Box to be made\n" {
		t.Errorf("the tool said %v %q, want the task waiting for the Box to be made", isErr, text)
	}
	text, isErr = asPerson(t, srv, "mia.session", "task_start", map[string]any{"repository": "example-org/shop-web", "prompt": "go", "box": "api"})
	if !isErr || text != refused+"\n" {
		t.Errorf("the tool with no wait said %v %q, want %q", isErr, text, refused)
	}
}
