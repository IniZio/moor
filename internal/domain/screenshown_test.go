package domain_test

import (
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheScreenTabShowsOnlyForALiveTaskThatHasABoxOrHasNotStarted(t *testing.T) {
	box := []domain.EventRow{{Kind: domain.KindBox, Data: []byte(`{"state":"ready"}`)}}
	for _, c := range []struct {
		name  string
		state domain.State
		rows  []domain.EventRow
		want  bool
	}{
		{"queued, no Box yet", domain.Queued, nil, true},
		{"running with a Box", domain.Running, box, true},
		{"waiting with a Box", domain.Waiting, box, true},
		{"running, no Box", domain.Running, nil, false},
		{"done, with a Box", domain.Done, box, false},
		{"cancelled, with a Box", domain.Cancelled, box, false},
	} {
		got, err := domain.ScreenShown(domain.Task{State: c.state}, func() ([]domain.EventRow, error) { return c.rows, nil })
		if err != nil || got != c.want {
			t.Errorf("%s: shown %v, %v, want %v", c.name, got, err, c.want)
		}
	}
}

func TestTheBoxRowsAreReadOnlyWhenTheAnswerNeedsThem(t *testing.T) {
	read := func() ([]domain.EventRow, error) { t.Error("read the Box rows"); return nil, nil }
	for _, st := range []domain.State{domain.Queued, domain.Starting, domain.Done} {
		if _, err := domain.ScreenShown(domain.Task{State: st}, read); err != nil {
			t.Error(err)
		}
	}
	boom := errors.New("down")
	if shown, err := domain.ScreenShown(domain.Task{State: domain.Running}, func() ([]domain.EventRow, error) { return nil, boom }); shown || !errors.Is(err, boom) {
		t.Errorf("a failed read gave %v, %v, want no screen and the error", shown, err)
	}
}
