package domain_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func boxRow(t *testing.T, seq int64, data string) domain.EventRow {
	t.Helper()
	return domain.EventRow{Task: "t1", Seq: seq, Kind: domain.KindBox, Data: json.RawMessage(data)}
}

func TestBoxStateOfFoldsABoxHistoryToItsLastState(t *testing.T) {
	note := domain.EventRow{Task: "t1", Seq: 1, Kind: domain.KindNote, Data: json.RawMessage(`{"text":"desk up"}`)}
	cases := []struct {
		name string
		rows []domain.EventRow
		want domain.BoxState
		has  bool
	}{
		{"no rows at all", nil, "", false},
		{"only rows of other kinds", []domain.EventRow{note}, "", false},
		{"starting", []domain.EventRow{boxRow(t, 2, `{"state":"starting"}`)}, domain.BoxStarting, true},
		{"starting then ready", []domain.EventRow{
			boxRow(t, 2, `{"state":"starting"}`), note, boxRow(t, 4, `{"state":"ready"}`),
		}, domain.BoxReady, true},
		{"ready, stopped, starting", []domain.EventRow{
			boxRow(t, 2, `{"state":"ready"}`), boxRow(t, 3, `{"state":"stopped"}`), boxRow(t, 4, `{"state":"starting"}`),
		}, domain.BoxStarting, true},
		{"failed", []domain.EventRow{
			boxRow(t, 2, `{"state":"starting"}`), boxRow(t, 3, `{"state":"failed","detail":"image pull failed"}`),
		}, domain.BoxFailed, true},
		{"a legacy row from a recreated Box is a Box that runs", []domain.EventRow{
			boxRow(t, 2, `{"gen":1,"home_commit":"abc"}`),
		}, domain.BoxReady, true},
		{"a legacy row then a stop", []domain.EventRow{
			boxRow(t, 2, `{"gen":1,"home_commit":"abc"}`), boxRow(t, 3, `{"state":"stopped"}`),
		}, domain.BoxStopped, true},
		{"a row that does not parse changes nothing", []domain.EventRow{
			boxRow(t, 2, `{"state":"ready"}`), boxRow(t, 3, `not json`),
		}, domain.BoxReady, true},
		{"a state this build does not know changes nothing", []domain.EventRow{
			boxRow(t, 2, `{"state":"starting"}`), boxRow(t, 3, `{"state":"hibernating"}`),
		}, domain.BoxStarting, true},
		{"only a state this build does not know", []domain.EventRow{boxRow(t, 2, `{"state":"hibernating"}`)}, "", false},
	}
	for _, c := range cases {
		got, has := domain.BoxStateOf(c.rows)
		if got != c.want || has != c.has {
			t.Errorf("%s: BoxStateOf = %q, %v; want %q, %v", c.name, got, has, c.want, c.has)
		}
	}
}

func TestAReopenedRunHasNoBoxUntilItStartsOne(t *testing.T) {
	reopen := domain.EventRow{Task: "t1", Seq: 4, Kind: domain.KindNote, Data: json.RawMessage(`{"text":"reopened: mia"}`)}
	firstRun := []domain.EventRow{
		boxRow(t, 1, `{"state":"ready"}`), boxRow(t, 2, `{"state":"ready","name":"web"}`), boxRow(t, 3, `{"state":"stopped"}`),
	}
	if got := domain.BoxStatesOf(append(firstRun, reopen)); len(got) != 0 {
		t.Errorf("after a reopen BoxStatesOf = %v, want no Box", got)
	}
	again := append(append(firstRun, reopen), boxRow(t, 5, `{"state":"starting","name":"web"}`))
	if got := domain.BoxStatesOf(again); len(got) != 1 || got[0].Name != "web" || got[0].State != domain.BoxStarting {
		t.Errorf("after a reopen and a start BoxStatesOf = %v, want web starting alone", got)
	}
	twice := append(slices.Clone(again), boxRow(t, 6, `{"state":"stopped","name":"web"}`), reopen, boxRow(t, 8, `{"state":"starting"}`))
	if got := domain.BoxStatesOf(twice); len(got) != 1 || got[0].Name != domain.MainBox || got[0].State != domain.BoxStarting {
		t.Errorf("after a second reopen BoxStatesOf = %v, want main starting alone", got)
	}
}

func TestBoxDataKeepsTheStateOutOfALegacyRow(t *testing.T) {
	data, err := json.Marshal(domain.BoxData{Gen: 2, HomeCommit: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != `{"gen":2,"home_commit":"abc"}` {
		t.Errorf("a row with no state is written as %s", got)
	}
}

func TestOnlyTheFourBoxStatesAreValid(t *testing.T) {
	for _, s := range []domain.BoxState{domain.BoxStarting, domain.BoxReady, domain.BoxStopped, domain.BoxFailed} {
		if !s.Valid() {
			t.Errorf("%q is not valid", s)
		}
	}
	for _, s := range []domain.BoxState{"", "none", "Ready"} {
		if s.Valid() {
			t.Errorf("%q is valid", s)
		}
	}
}
