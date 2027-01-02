package web

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/a-h/templ"

	"github.com/IniZio/moor/internal/domain"
)

type defaultable struct {
	roomy
	set *[]domain.RunnerID
}

func (d defaultable) SetDefault(_ context.Context, id domain.RunnerID) error {
	*d.set = append(*d.set, id)
	return nil
}

func twoHosts() []domain.Machine {
	room := domain.Room{Slots: 3, Free: 3, Proto: 9}
	gone := stored("m3", "build-3", room)
	gone.RevokedAt = gone.HeardAt
	return []domain.Machine{stored("m1", "build-1", room), stored("m2", "build-2", room), gone}
}

func hostRig(ms ...domain.Machine) (*personRig, *[]domain.RunnerID) {
	g, set := newPersonRig(), &[]domain.RunnerID{}
	g.tune = func(_ *Config, d *Deps) { d.Machines, d.BoxStarts = defaultable{roomy{ms: ms}, set}, &boxStarts{} }
	return g, set
}

func TestAStartAsksForAHostByNameAndOneThatIsGoneOrNotTheBoxesIsRefused(t *testing.T) {
	g, _ := hostRig(twoHosts()...)
	srv := g.portal(t)
	start := map[string]any{"repository": "example-org/shop-web", "prompt": "go", "host": "build-2"}
	if text, isErr := asPerson(t, srv, "mia.session", "task_start", start); isErr {
		t.Fatal(text)
	}
	if ts := g.mem.Tasks(); len(ts) != 1 || ts[0].Host != "m2" {
		t.Fatalf("made %+v, want one task that asks for m2", ts)
	}
	for _, c := range []struct{ more, want string }{
		{`"host":"build-3"`, "Host build-3 was revoked."},
		{`"host":"nope"`, "There is no host nope. The hosts are build-1, build-2."},
		{`"box":"api","host":"build-2"`, "Box api is on build-1, and its tasks run there."},
	} {
		code, why := apiSays(t, srv.URL, "mia.session", http.MethodPost, "/api/tasks", `{"repository":"example-org/shop-web","prompt":"go",`+c.more+`}`)
		if code != http.StatusUnprocessableEntity || why != c.want || len(g.mem.Tasks()) != 1 {
			t.Errorf("%s: %d %q, want refused with %q", c.more, code, why, c.want)
		}
	}
	if code, why := apiSays(t, srv.URL, "mia.session", http.MethodPost, "/api/tasks", `{"repository":"example-org/shop-web","prompt":"go","box":"api","host":"build-1"}`); code != http.StatusCreated {
		t.Errorf("the Box's own host: %d %q, want started", code, why)
	}
}

func TestABoxIsAskedForOnTheHostNamed(t *testing.T) {
	g, _ := hostRig(twoHosts()...)
	k, tune := &heldKeeper{}, g.tune
	g.tune = func(c *Config, d *Deps) { tune(c, d); d.HeldBoxes, d.BoxList = k, boxesOf{} }
	srv := g.portal(t)
	if text, isErr := asPerson(t, srv, "mia.session", "box_new", map[string]any{"name": "api", "host": "build-2", "wait_seconds": 0}); isErr {
		t.Fatal(text)
	}
	if code, why := apiSays(t, srv.URL, "mia.session", http.MethodPost, "/api/boxes", `{"name":"web","host":"build-1"}`); code != http.StatusCreated {
		t.Fatalf("%d %q", code, why)
	}
	if len(k.asked) != 2 || !strings.HasSuffix(k.asked[0], " on m2") || !strings.HasSuffix(k.asked[1], " on m1") {
		t.Errorf("asked %q, want api on m2 and web on m1", k.asked)
	}
	if code, why := apiSays(t, srv.URL, "mia.session", http.MethodPost, "/api/boxes", `{"name":"db","host":"build-3"}`); code != http.StatusUnprocessableEntity || why != "Host build-3 was revoked." || len(k.asked) != 2 {
		t.Errorf("a revoked host: %d %q, asked %q", code, why, k.asked)
	}
}

func TestTheDefaultHostIsSetByNameAndCleared(t *testing.T) {
	g, set := hostRig(twoHosts()...)
	srv := g.portal(t)
	for body, want := range map[string]int{
		`{"host":"build-3"}`: http.StatusUnprocessableEntity, `{}`: http.StatusBadRequest, `{"host":"nope"}`: http.StatusUnprocessableEntity,
	} {
		if code, why := apiSays(t, srv.URL, "mia.session", http.MethodPut, "/api/hosts/default", body); code != want {
			t.Errorf("%s: %d %q, want %d", body, code, why, want)
		}
	}
	for _, body := range []string{`{"host":"build-2"}`, `{"host":""}`} {
		if code, why := apiSays(t, srv.URL, "mia.session", http.MethodPut, "/api/hosts/default", body); code != http.StatusNoContent {
			t.Errorf("%s: %d %q", body, code, why)
		}
	}
	if !slices.Equal(*set, []domain.RunnerID{"m2", ""}) {
		t.Errorf("set %q, want m2 then none", *set)
	}
}

func TestTheHostChoiceListsJoinedHostsAfterTheDefaultAndIsLeftOutWithOneHost(t *testing.T) {
	ms := twoHosts()
	labels := func(ms []domain.Machine) string {
		var out []string
		for _, c := range hostChoices(ms) {
			out = append(out, c.Value+"="+c.Label)
		}
		return strings.Join(out, " ")
	}
	if got := labels(ms); got != "=Any host m1=build-1 m2=build-2" {
		t.Errorf("choices %q", got)
	}
	ms[0].Default = true
	if got := labels(ms); got != "=Default (build-1) m1=build-1 m2=build-2" {
		t.Errorf("choices with a default %q", got)
	}
	if got := labels([]domain.Machine{ms[0], ms[2]}); got != "" {
		t.Errorf("one joined host gives %q, want no choice", got)
	}
}

func TestTheFormsOfferTheHostsAndTheHostsPageShowsAndSetsTheDefault(t *testing.T) {
	ms := twoHosts()
	ms[0].Default = true
	drawn := func(c templ.Component) string {
		t.Helper()
		var b strings.Builder
		if err := c.Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	menu := repoMenu{Seen: []domain.Repo{shopWeb}, Hosts: hostChoices(ms)}
	hasAll(t, drawn(taskBox(menu, false)), `name="host"`, "Default (build-1)", ">build-2<")
	hasAll(t, drawn(newBox(menu)), `name="host"`, "Default (build-1)", ">build-2<")
	menu.Hosts = nil
	for name, form := range map[string]string{"start": drawn(taskBox(menu, false)), "New Box": drawn(newBox(menu))} {
		if strings.Contains(form, `name="host"`) {
			t.Errorf("the %s form offers a host with none to choose between", name)
		}
	}
	page := drawn(machinesRefreshed(machineViews(ms, "", nil, ms[0].HeardAt), defaultChoices(ms)))
	hasAll(t, page, `hx-put="/api/hosts/default"`, "Work that names no host runs only there.", `<option value="m1" selected>build-1</option>`, `>default</span>`)
	if strings.Contains(page, ">build-3</option>") {
		t.Error("a revoked host is offered as the default")
	}
}

func TestAWaitForOneHostNamesItAndWhy(t *testing.T) {
	asks := queuedBoxes("20", 1)
	asks.Host = "m2"
	plain, revoked := queuedBoxes("20", 1), queuedBoxes("20", 1)
	revoked.Host = "m3"
	full, away := twoHosts(), twoHosts()
	full[1].Room = &domain.Room{Slots: 1, Holders: []domain.TaskID{"7"}, Proto: 9}
	away[1].Holder, away[1].HeardAt = "", away[1].HeardAt.AddDate(0, 0, -1)
	draining := twoHosts()
	draining[1].DrainingSince, draining[1].Room = draining[1].HeardAt, &domain.Room{Slots: 3, Free: 3, Draining: true, Proto: 9}
	def := slices.Clone(full)
	def[1].Default = true
	removed := twoHosts()[:1]
	for name, c := range map[string]struct {
		ms   []domain.Machine
		t    domain.Task
		want string
	}{
		"full":         {full, asks, "Queued for a free slot on build-2, the host this task asks for. build-2's slots are taken by #7."},
		"default full": {def, plain, "Queued for a free slot on build-2, the default host. build-2's slots are taken by #7."},
		"away":         {away, asks, "Queued for build-2, the host this task asks for. build-2 is not linked."},
		"draining":     {draining, asks, "Queued for build-2, the host this task asks for. build-2 is draining and takes no new tasks."},
		"revoked":      {twoHosts(), revoked, "Queued for a host that was removed. Stop this task and start it on another host."},
		"removed":      {removed, asks, "Queued for a host that was removed. Stop this task and start it on another host."},
	} {
		s := placedServer(roomy{ms: c.ms}, c.t)
		if v := s.waitsFor(context.Background(), c.t); v == nil || v.Line() != c.want {
			t.Errorf("%s: %+v, want %q", name, v, c.want)
		}
	}
	if v := placedServer(roomy{ms: full}, plain).waitsFor(context.Background(), plain); v != nil {
		t.Errorf("with no default a free host takes the task, yet it waits %+v", v)
	}
}
