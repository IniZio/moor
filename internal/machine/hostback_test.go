package machine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

type severalHosts struct {
	Store
	ms []domain.Machine
}

func (s severalHosts) Machines(context.Context) ([]domain.Machine, error) { return s.ms, nil }

func TestANewBoxRefusedForAHostThatLinksAgainSoonSaysItIsRestarting(t *testing.T) {
	now := time.Now()
	host := func(id domain.RunnerID, heard time.Duration, change func(*domain.Machine)) domain.Machine {
		m := domain.Machine{ID: id, Name: string(id), PubKey: []byte{1}, HeardAt: now.Add(-heard), Room: &domain.Room{Slots: 2, Free: 2, Proto: wire.ProtoHeldBox}}
		if change != nil {
			change(&m)
		}
		return m
	}
	linkedFull := func(m *domain.Machine) {
		m.Holder, m.Room = "p1", &domain.Room{Slots: 2, Taken: 2, Proto: wire.ProtoHeldBox}
	}
	for _, c := range []struct {
		name  string
		asked domain.RunnerID
		ms    []domain.Machine
		back  bool
	}{
		{"the only host", "", []domain.Machine{host("a", 30*time.Second, nil)}, true},
		{"the host asked for", "a", []domain.Machine{host("a", 90*time.Second, nil), host("b", 0, linkedFull)}, true},
		{"the default host", "", []domain.Machine{host("a", 30*time.Second, func(m *domain.Machine) { m.Default = true }), host("b", 0, linkedFull)}, true},
		{"one about to restart for an update", "", []domain.Machine{host("a", 0, func(m *domain.Machine) { m.Holder, m.Room.Updating = "p1", true })}, true},
		{"one linked before its first pass", "", []domain.Machine{host("a", 0, func(m *domain.Machine) { m.Holder, m.Room = "p1", nil })}, true},
		{"away for long", "", []domain.Machine{host("a", time.Hour, nil)}, false},
		{"revoked", "", []domain.Machine{host("a", time.Second, func(m *domain.Machine) { m.RevokedAt = now })}, false},
		{"draining", "a", []domain.Machine{host("a", time.Second, func(m *domain.Machine) { m.DrainingSince = now })}, false},
		{"another host is linked and full", "", []domain.Machine{host("a", time.Second, nil), host("b", 0, linkedFull)}, false},
		{"full", "", []domain.Machine{host("b", 0, linkedFull)}, false},
	} {
		k, _ := makeRig(t, 1, wire.ProtoHeldBox)
		k.h.c.cfg.Clock = clockAt(now)
		k.h.c.cfg.Store = severalHosts{Store: k.h.c.cfg.Store, ms: c.ms}
		_, err := k.h.c.MakeBoxFor(context.Background(), "kai", "api", time.Hour, domain.Repo{}, c.asked)
		var refused domain.BoxRefusal
		if !errors.As(err, &refused) || errors.Is(err, domain.ErrLinkMoving) != c.back {
			t.Errorf("%s: %v, want refused, and worth waiting for: %v", c.name, err, c.back)
		}
		if c.back && !strings.Contains(string(refused), "a is restarting") {
			t.Errorf("%s: %q does not say a is restarting", c.name, refused)
		}
	}
}

type clockAt time.Time

func (c clockAt) Now() time.Time { return time.Time(c) }
