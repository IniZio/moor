package link

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func acceptedWith(t *testing.T, facts func(context.Context) *domain.HostFacts) Accepted {
	t.Helper()
	ts := newTestServer(t, nil)
	cfg := ts.agent()
	cfg.Facts = facts
	c, _, err := Dial(dialCtx(t), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	select {
	case acc := <-ts.accepted:
		return acc
	case <-time.After(5 * time.Second):
		t.Fatal("the server accepted no handshake")
	}
	return Accepted{}
}

func TestAHelloWithFactsIsAcceptedWithThemAndAHelloWithoutIsAcceptedWithNone(t *testing.T) {
	want := domain.HostFacts{KVM: true, Tun: true, Processors: 8, CPUFloor: 2, Docker: "", Linger: true}
	got := acceptedWith(t, func(context.Context) *domain.HostFacts { return &want })
	if got.Facts == nil || !reflect.DeepEqual(*got.Facts, want) {
		t.Errorf("accepted with facts %+v, want %+v", got.Facts, want)
	}
	if none := acceptedWith(t, nil); none.Facts != nil {
		t.Errorf("a runner that reports none was accepted with %+v", none.Facts)
	}
}
