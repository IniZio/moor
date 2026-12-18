package machine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func TestAShellInANamedBoxOnARunnerBeforeNamedShellsIsRefusedNamingItsProtocol(t *testing.T) {
	k, l := execRig(t, wire.ProtoBoxShell)
	_, err := k.h.c.BoxShell(context.Background(), "t1", "api", wire.Size{Cols: 80, Rows: 24})
	if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "Box api") || !strings.Contains(err.Error(), "protocol 13") {
		t.Errorf("a shell in Box api on a protocol 13 runner gave %v, want a refusal naming Box api and protocol 13", err)
	}
	if sent := l.bodies(); len(sent) != 0 {
		t.Errorf("the refused shell sent %+v", sent)
	}
}
