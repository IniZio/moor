package main

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/hostcheck"
)

func TestTheHostsPageIsAtHostsAndNoWordOfItSaysMachine(t *testing.T) {
	t.Parallel()
	a := newApp(t, withPublicURL)
	r := a.do(get("Mia", "/hosts"))
	r.has(t, http.StatusOK, "Add host", "No hosts yet", "Tasks wait in the queue until you add one.",
		"Only the person who added a host can drain, disconnect, revoke or remove it.", `href="/hosts"`, `sse-connect="/api/hosts/events?since=`, `hx-get="/api/hosts"`)
	for _, old := range []string{"Add machine", "No machines", "Machines", "a machine"} {
		r.lacks(t, old)
	}
	r.lacks(t, "Waiting for the host to link", `hx-post="/api/hosts"`)
	a.do(req{method: http.MethodPost, path: "/api/hosts", person: "Mia"}).has(t, http.StatusCreated, `"join_command":`, `"host":{`)
}

func TestTheOldMachineAddressesAnswerNotFoundWithNoRedirect(t *testing.T) {
	t.Parallel()
	a := newApp(t, withPublicURL)
	for _, r := range []req{
		get("Mia", "/machines"), get("Mia", "/api/machines"), get("Mia", "/api/machines/events"), get("Mia", "/api/machines/m1/menu"),
		{method: http.MethodPost, path: "/api/machines", person: "Mia"},
		{method: http.MethodPost, path: "/api/machines/m1/drain", person: "Mia"},
		{method: http.MethodDelete, path: "/api/machines/m1", person: "Mia"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		r.ctx = ctx
		got := a.do(r)
		cancel()
		if got.code != http.StatusNotFound {
			t.Errorf("%s %s answered %d, want 404", r.method, r.path, got.code)
		}
	}
}

type hostJSON struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	State      string          `json:"state"`
	EnrolledBy string          `json:"enrolled_by"`
	Controls   bool            `json:"controls"`
	Can        json.RawMessage `json:"can"`
}

func (a *app) hostList(person string) map[string]hostJSON {
	a.t.Helper()
	r := a.do(get(person, "/api/hosts"))
	r.has(a.t, http.StatusOK)
	var out struct {
		Hosts []hostJSON `json:"hosts"`
	}
	if err := json.Unmarshal([]byte(r.body), &out); err != nil {
		a.t.Fatal(err)
	}
	rows := map[string]hostJSON{}
	for _, h := range out.Hosts {
		rows[h.ID] = h
	}
	return rows
}

func TestTheHostsApiAddsAHostAsHostAndListsHostsWithCanNullUntilARunnerReportsOne(t *testing.T) {
	t.Parallel()
	a := newApp(t, withPublicURL)
	r := a.do(req{method: http.MethodPost, path: "/api/hosts", person: "Mia"})
	r.has(t, http.StatusCreated, `"host":{`, `"join_command":"moor-runner join `)
	r.lacks(t, "machine")
	var added struct {
		Host struct{ ID, State string } `json:"host"`
	}
	if err := json.Unmarshal([]byte(r.body), &added); err != nil || added.Host.State != "joining" {
		t.Fatalf("added %+v, %v", added, err)
	}
	list := a.do(get("Mia", "/api/hosts"))
	list.has(t, http.StatusOK, `"hosts":[`, `"can":null`)
	list.lacks(t, "machine")
	if got := a.hostList("Ken")[added.Host.ID]; got.State != "joining" || got.EnrolledBy != "Mia" || got.Controls {
		t.Errorf("another member sees %+v", got)
	}
	a.do(req{method: http.MethodPost, path: "/api/hosts/" + added.Host.ID + "/revoke", person: "Mia"}).has(t, http.StatusNoContent)
	a.do(req{method: http.MethodDelete, path: "/api/hosts/" + added.Host.ID, person: "Mia"}).has(t, http.StatusNoContent)
	if _, ok := a.hostList("Mia")[added.Host.ID]; ok {
		t.Error("a removed host is still listed")
	}
}

func TestAHostThatReportsFactsAtItsLinkShowsWhatItCanDoAndOneThatReportsNoneSaysItsRunnerIsOlder(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.DSN(t), "127.0.0.1:0")
	newer, older := enrol(t, p, "host-new"), enrol(t, p, "host-old")
	newer.facts = &hostcheck.Facts{Docker: "", KVM: false, Tun: true, TunOpen: true, Processors: 4, CPUFloor: 2, UserManager: true, Linger: true}
	newer.run(t, p.addr)
	older.run(t, p.addr)
	eventually(t, "both hosts linked and the first one's facts noted, which the link writes after it counts as linked", func() bool {
		l := p.hostList("Mia")
		return l[newer.id].State == "linked" && l[older.id].State == "linked" && string(l[newer.id].Can) != "null"
	})
	list := p.hostList("Mia")
	var can hostcheck.Facts
	if err := json.Unmarshal(list[newer.id].Can, &can); err != nil || can.KVM || !can.Tun || can.Processors != 4 {
		t.Errorf("the API gives can %s (%v), want what the runner reported", list[newer.id].Can, err)
	}
	if got := string(list[older.id].Can); got != "null" {
		t.Errorf("a runner that reports none has can %s, want null", got)
	}
	page := html.UnescapeString(p.do(get("Mia", "/hosts")).body)
	newRow, oldRow := rowOf(t, page, newer.id), rowOf(t, page, older.id)
	for _, want := range []string{"/dev/kvm is missing", "Docker answers for this user", "4 processors, at least the floor of 2"} {
		if !strings.Contains(newRow, want) {
			t.Errorf("the row of the host that reported facts lacks %q: %s", want, newRow)
		}
	}
	if strings.Contains(newRow, "runner is older") {
		t.Errorf("the host that reported facts says its runner is older: %s", newRow)
	}
	if !strings.Contains(oldRow, "This host's runner is older and does not report what it can do.") || strings.Contains(oldRow, "Docker answers") {
		t.Errorf("the row of the host that reported none: %s", oldRow)
	}
}
