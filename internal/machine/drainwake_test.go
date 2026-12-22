package machine

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// drainingStore is a slotStore whose machine drains.
type drainingStore struct{ slotStore }

func (s drainingStore) Machine(ctx context.Context, id domain.RunnerID) (domain.Machine, error) {
	m, err := s.slotStore.Machine(ctx, id)
	m.DrainingSince = time.Unix(1, 0)
	return m, err
}

func TestADrainingMachineWakesItsWaitingTaskButPlacesNoNewOne(t *testing.T) {
	k, ended := startsRig(t)
	k.h.c.cfg.Store = drainingStore{k.h.c.cfg.Store.(slotStore)}
	if _, err := k.svc.StartByPerson(context.Background(), task.StartInput{ID: "t3", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	*ended = true
	k.placeOnce()
	if got := k.load("t1"); got.State != domain.Running {
		t.Fatalf("t1 is %s on a draining machine with a free slot, want running", got.State)
	}
	if len(k.link.sends) != 1 || !strings.HasPrefix(k.link.sends[0].Text, domain.StartsEndedPrefix) {
		t.Fatalf("typed %+v, want the line of how its started tasks ended", k.link.sends)
	}
	if k.link.started("t3") {
		t.Fatal("a draining machine placed a new task")
	}
}
