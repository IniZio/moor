package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

type notHostLink struct{ *fakeLink }

func (l notHostLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	s, err := l.fakeLink.Open(ctx, op, body, out)
	if rep, ok := out.(*wire.RunnerReportReply); ok {
		rep.NotHost = true
	}
	return s, err
}

func TestARunnersOwnMemoryHoldsNoTaskThatRunsOnAnotherHost(t *testing.T) {
	k := newKeepRig(t)
	k.link.mem = 1 << 30
	m := domain.Machine{ID: "r1", Name: "cluster"}
	if k.h.shortOf(context.Background(), m) == (domain.HostShort{}) {
		t.Fatal("a host with 1 GiB available is short of nothing")
	}
	k.h.link = notHostLink{k.link}
	if got := k.h.shortOf(context.Background(), m); got != (domain.HostShort{}) {
		t.Errorf("the cluster is said to be short: %+v", got)
	}
}
