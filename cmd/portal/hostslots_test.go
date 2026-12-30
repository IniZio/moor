package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// slotsRow is the slots a host's row shows in the JSON list.
type slotsRow struct {
	ID       string `json:"id"`
	Slots    int    `json:"slots"`
	Set      *int   `json:"slots_set"`
	Reported int    `json:"slots_reported"`
	InUse    int    `json:"in_use"`
}

func slotsOf(t *testing.T, a *app, person, id string) slotsRow {
	t.Helper()
	r := a.do(get(person, "/api/hosts"))
	r.has(t, http.StatusOK)
	var out struct {
		Hosts []slotsRow `json:"hosts"`
	}
	if err := json.Unmarshal([]byte(r.body), &out); err != nil {
		t.Fatal(err)
	}
	for _, h := range out.Hosts {
		if h.ID == id {
			return h
		}
	}
	t.Fatalf("no host %s in %s", id, r.body)
	return slotsRow{}
}

func setSlots(a *app, person, id, body string) reply {
	return a.do(req{method: http.MethodPost, path: "/api/hosts/" + id + "/slots", person: person, json: true, body: body})
}

func TestOnlyTheMemberWhoAddedAHostSetsItsSlotsAndNullGoesBackToTheRunnersNumber(t *testing.T) {
	t.Parallel()
	a := newApp(t, withPublicURL)
	id, token := a.addMachine("Mia")
	a.join(id, token, "host-a")
	setSlots(a, "Ken", id, `{"slots": 3}`).has(t, http.StatusForbidden, "Only the member who added this host can change it.")
	if got := slotsOf(t, a, "Mia", id); got.Set != nil {
		t.Fatalf("a stranger's refused call set %d", *got.Set)
	}
	setSlots(a, "Mia", id, `{"slots": 3}`).has(t, http.StatusNoContent)
	for _, who := range []string{"Mia", "Ken"} {
		if got := slotsOf(t, a, who, id); got.Set == nil || *got.Set != 3 || got.Slots != 3 || got.Reported != 0 {
			t.Errorf("%s reads %+v after Mia set 3, want slots 3, set 3, reported 0", who, got)
		}
	}
	setSlots(a, "Mia", id, `{"slots": null}`).has(t, http.StatusNoContent)
	if got := slotsOf(t, a, "Mia", id); got.Set != nil || got.Slots != got.Reported {
		t.Errorf("after null the host reads %+v, want no set number and the runner's", got)
	}
	setSlots(a, "Mia", "no-such-host", `{"slots": 2}`).has(t, http.StatusNotFound)
}

func TestASlotsBodyThatIsNotAWholeNumberFromOneToNinetyNineIsRefusedWithOneSentence(t *testing.T) {
	t.Parallel()
	a := newApp(t, withPublicURL)
	id, token := a.addMachine("Mia")
	a.join(id, token, "host-a")
	setSlots(a, "Mia", id, `{"slots": 4}`).has(t, http.StatusNoContent)
	for _, bad := range []string{`{"slots": 0}`, `{"slots": -1}`, `{"slots": 100}`, `{"slots": 2.5}`, `{"slots": "3"}`, `{"slots": true}`, `{}`, `{"slots": 2, "extra": 1}`, `[]`, `{`, ""} {
		setSlots(a, "Mia", id, bad).has(t, http.StatusBadRequest, "from 1 to 99")
	}
	if got := slotsOf(t, a, "Mia", id); got.Set == nil || *got.Set != 4 {
		t.Errorf("refused bodies changed the number: %+v, want it still 4", got)
	}
}

func TestTheHostsPageSavesTheSlotsAFormSendsAndAnEmptyFieldGoesBackToTheRunners(t *testing.T) {
	t.Parallel()
	a := newApp(t, withPublicURL)
	id, token := a.addMachine("Mia")
	a.join(id, token, "host-a")
	form := func(person, v string) req {
		return hx(req{method: http.MethodPost, path: "/api/hosts/" + id + "/slots", person: person, form: map[string][]string{"slots": {v}}})
	}
	r := a.do(form("Mia", "5"))
	r.has(t, http.StatusOK)
	if r.header.Get("HX-Trigger") != "hosts-changed" {
		t.Errorf("the page is not told to refresh: %q", r.header.Get("HX-Trigger"))
	}
	if got := slotsOf(t, a, "Mia", id); got.Set == nil || *got.Set != 5 {
		t.Fatalf("the form left %+v, want set 5", got)
	}
	a.do(form("Mia", "0")).has(t, http.StatusUnprocessableEntity, "from 1 to 99")
	a.do(form("Ken", "2")).has(t, http.StatusForbidden, "Only the member who added this host can change it.")
	a.do(form("Mia", "")).has(t, http.StatusOK)
	if got := slotsOf(t, a, "Mia", id); got.Set != nil {
		t.Errorf("an empty field left %+v, want the runner's number", got)
	}
}

// slotsRig is two portal copies on one database and a host linked to the first that reports slots.
func slotsRig(t *testing.T, slots int) (a, b *replica, m *machineRig) {
	t.Helper()
	dsn := pgtest.DSN(t)
	a, b = startReplica(t, dsn, "127.0.0.1:0"), startReplica(t, dsn, "127.0.0.1:0")
	a.withRepos()
	m = enrol(t, a, "host-a")
	m.slots = slots
	m.run(t, a.addr)
	eventually(t, "the host linked and said its slots", func() bool {
		return a.machines("Mia")[m.id].State == "linked" && slotsOf(t, a.app, "Mia", m.id).Reported == slots
	})
	return a, b, m
}

func linkGen(t *testing.T, a *replica, id string) int64 {
	t.Helper()
	_, db := a.tasks()
	got, err := db.Machine(context.Background(), domain.RunnerID(id))
	if err != nil {
		t.Fatal(err)
	}
	return got.LinkGen
}

func TestARaisedNumberSetOnTheOtherCopyStartsAQueuedTaskWithNoRelink(t *testing.T) {
	t.Parallel()
	a, b, m := slotsRig(t, 1)
	_, db := a.tasks()
	first, second := a.startTask("first"), a.startTask("second")
	eventually(t, "the first task running", stateIs(t, db, first, domain.Running))
	a.stays(t, second, domain.Queued)
	gen := linkGen(t, a, m.id)
	setSlots(b.app, "Mia", m.id, `{"slots": 2}`).has(t, http.StatusNoContent)
	eventually(t, "the second task running", stateIs(t, db, second, domain.Running))
	if got := linkGen(t, a, m.id); got != gen {
		t.Errorf("the link generation moved from %d to %d: the host relinked", gen, got)
	}
	if got := slotsOf(t, a.app, "Mia", m.id); got.Reported != 1 || got.Slots != 2 || got.InUse != 2 {
		t.Errorf("the host reads %+v, want the runner's 1, 2 slots, 2 in use", got)
	}
}

func TestALoweredNumberStopsNothingAndHoldsANewTaskUntilTheUseFallsUnderIt(t *testing.T) {
	t.Parallel()
	a, b, m := slotsRig(t, 2)
	_, db := a.tasks()
	first, second := a.startTask("first"), a.startTask("second")
	eventually(t, "both running", func() bool {
		return stateIs(t, db, first, domain.Running)() && stateIs(t, db, second, domain.Running)()
	})
	setSlots(b.app, "Mia", m.id, `{"slots": 1}`).has(t, http.StatusNoContent)
	eventually(t, "the other copy's number seen", func() bool { return slotsOf(t, a.app, "Mia", m.id).Slots == 1 })
	third := a.startTask("third")
	a.stays(t, third, domain.Queued)
	for _, id := range []domain.TaskID{first, second} {
		if got, _ := db.Load(context.Background(), id); got.State != domain.Running || !m.host.holds(string(id)) {
			t.Fatalf("task %s is %s, held %v after the number went down, want running and held", id, got.State, m.host.holds(string(id)))
		}
	}
	close(m.sessions.end(string(first)))
	eventually(t, "the first task failed", stateIs(t, db, first, domain.Failed))
	a.stays(t, third, domain.Queued)
	close(m.sessions.end(string(second)))
	eventually(t, "the third task running once the use fell under the number", stateIs(t, db, third, domain.Running))
}

func TestARelinkKeepsTheNumberAPersonSet(t *testing.T) {
	t.Parallel()
	a, _, m := slotsRig(t, 1)
	setSlots(a.app, "Mia", m.id, `{"slots": 3}`).has(t, http.StatusNoContent)
	gen := linkGen(t, a, m.id)
	a.do(req{method: http.MethodPost, path: "/api/hosts/" + m.id + "/disconnect", person: "Mia"}).has(t, http.StatusNoContent)
	eventually(t, "the host linked again", func() bool { return linkGen(t, a, m.id) > gen && a.machines("Mia")[m.id].State == "linked" })
	time.Sleep(200 * time.Millisecond)
	if got := slotsOf(t, a.app, "Mia", m.id); got.Set == nil || *got.Set != 3 || got.Reported != 1 || got.Slots != 3 {
		t.Errorf("after the relink the host reads %+v, want set 3, the runner's 1, 3 slots", got)
	}
}

func TestTheHostsPageShowsTheSlotsFieldToTheMemberWhoAddedTheHostAndTheNumbersToTheRest(t *testing.T) {
	t.Parallel()
	a, _, m := slotsRig(t, 1)
	setSlots(a.app, "Mia", m.id, `{"slots": 3}`).has(t, http.StatusNoContent)
	field := `name="slots"`
	mine := rowOf(t, a.do(get("Mia", "/hosts")).body, m.id)
	for _, want := range []string{field, "of", "in use", "Set here. The runner reports 1."} {
		if !strings.Contains(mine, want) {
			t.Errorf("the adder's row lacks %q: %s", want, mine)
		}
	}
	theirs := rowOf(t, a.do(get("Ken", "/hosts")).body, m.id)
	if strings.Contains(theirs, field) {
		t.Errorf("another member's row holds the field: %s", theirs)
	}
	for _, want := range []string{"0 of 3 in use", "Set here. The runner reports 1."} {
		if !strings.Contains(theirs, want) {
			t.Errorf("another member's row lacks %q: %s", want, theirs)
		}
	}
	setSlots(a.app, "Mia", m.id, `{"slots": null}`).has(t, http.StatusNoContent)
	if row := rowOf(t, a.do(get("Mia", "/hosts")).body, m.id); strings.Contains(row, "Set here.") || !strings.Contains(row, field) {
		t.Errorf("with no number set the row should hold the field and no \"Set here\" line: %s", row)
	}
}

// bigRig is slotsRig with the saved task big, whose tasks hold two Boxes each, saved on the first copy.
func bigRig(t *testing.T, slots int) (a, b *replica, m *machineRig) {
	t.Helper()
	a, b, m = slotsRig(t, slots)
	if _, err := a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: "tasks/big.yaml", Text: bigSpec("big"), By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	return a, b, m
}

func TestAHostWhoseOneRunningTaskHoldsTwoSlotsReadsTwoInUseOnThePageAndInTheAPI(t *testing.T) {
	t.Parallel()
	a, _, m := bigRig(t, 3)
	_, db := a.tasks()
	id := a.runBig("big")
	eventually(t, "the task of 2 Boxes running", stateIs(t, db, id, domain.Running))
	eventually(t, "the host reads 2 in use", func() bool { return slotsOf(t, a.app, "Ken", m.id).InUse == 2 })
	for _, who := range []string{"Mia", "Ken"} {
		row := rowOf(t, a.do(get(who, "/hosts")).body, m.id)
		if !strings.Contains(row, ">Slots<") {
			t.Errorf("%s's row does not name the slots: %s", who, row)
		}
		if who == "Ken" && !strings.Contains(row, "2 of 3 in use") {
			t.Errorf("Ken's row does not read 2 of 3 in use: %s", row)
		}
		if who == "Mia" && (!strings.Contains(row, ">2 of<") || !strings.Contains(row, `aria-label="Slots of host-a"`)) {
			t.Errorf("Mia's row does not read 2 of, with a field named Slots of host-a: %s", row)
		}
	}
}

func TestANumberLoweredUnderTheUseReadsTheSlotsTaken(t *testing.T) {
	t.Parallel()
	a, b, m := bigRig(t, 4)
	_, db := a.tasks()
	first, second := a.runBig("big"), a.runBig("big")
	eventually(t, "both tasks of 2 Boxes running", func() bool {
		return stateIs(t, db, first, domain.Running)() && stateIs(t, db, second, domain.Running)()
	})
	setSlots(b.app, "Mia", m.id, `{"slots": 2}`).has(t, http.StatusNoContent)
	eventually(t, "the host reads 4 in use of 2", func() bool {
		got := slotsOf(t, a.app, "Ken", m.id)
		return got.Slots == 2 && got.InUse == 4
	})
	if row := rowOf(t, a.do(get("Ken", "/hosts")).body, m.id); !strings.Contains(row, "4 of 2 in use") {
		t.Errorf("the row does not read 4 of 2 in use: %s", row)
	}
}
