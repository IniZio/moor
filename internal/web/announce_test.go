package web

import (
	"context"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

type endedNotices struct {
	watchNotify
	notices []domain.Notice
}

func (e endedNotices) ClaimNotices(context.Context) ([]domain.Notice, error) { return e.notices, nil }

type loadOnly struct {
	TaskReader
	tasks map[domain.TaskID]domain.Task
}

func (l loadOnly) Load(_ context.Context, id domain.TaskID) (domain.Task, error) {
	return l.tasks[id], nil
}

type announced struct{ got []domain.TaskID }

func (a *announced) Ended(_ context.Context, t domain.Task) error {
	a.got = append(a.got, t.ID)
	return nil
}

func TestEachEndedTaskTheNotifierClaimsIsAnnouncedOnce(t *testing.T) {
	ended := domain.Task{ID: "41", State: domain.Done, Spec: &domain.Spec{Name: "cve-sweep"}}
	running := domain.Task{ID: "42", State: domain.Running}
	log := &announced{}
	deps := Deps{
		Notify:   endedNotices{notices: []domain.Notice{{Task: "41"}, {Task: "42"}}},
		Tasks:    loadOnly{tasks: map[domain.TaskID]domain.Task{"41": ended, "42": running}},
		Announce: log,
	}
	if err := NewNotifier(deps, &pushLog{}).Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(log.got, []domain.TaskID{"41"}) {
		t.Errorf("announced %v, want the ended task 41 alone", log.got)
	}
}
