package machine

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func TestABoxScreenOnARunnerBeforeTheScreenIsRefusedAsAnOldRunner(t *testing.T) {
	k, l := execRig(t, wire.ProtoRevive)
	_, err := k.h.c.BoxScreen(context.Background(), "t1", "api", false)
	if !errors.Is(err, domain.ErrOldRunner) || !errors.Is(err, domain.ErrRefused) {
		t.Errorf("a screen on a protocol %d runner gave %v, want an old runner refused", wire.ProtoRevive, err)
	}
	if sent := l.bodies(); len(sent) != 0 {
		t.Errorf("the refused screen sent %+v", sent)
	}
}

func TestABoxScreenGoesToTheTasksRunnerNamingTheBoxAndMode(t *testing.T) {
	k, l := execRig(t, wire.ProtoBoxScreen)
	st, err := k.h.c.BoxScreen(context.Background(), "t1", "api", true)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	sent := l.bodies()
	if len(sent) != 1 {
		t.Fatalf("sent %+v, want one screen", sent)
	}
	if s, ok := sent[0].(wire.BoxScreen); !ok || s.Task != "t1" || s.Name != "api" || !s.Steer {
		t.Errorf("box.screen sent %+v, want Box api of t1 steering", sent[0])
	}
}
