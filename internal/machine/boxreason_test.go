package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheBoxStartingRowNamesTheCommandThatStartedIt(t *testing.T) {
	k, _ := lazyRig(t)
	k.taskOn("t1")
	if _, err := k.h.c.EnsureBox(context.Background(), "t1", domain.MainBox, false, "npm test"); err != nil {
		t.Fatal(err)
	}
	if got := k.boxStates("t1"); len(got) != 2 || got[0] != "starting:npm test" || got[1] != "ready:" {
		t.Fatalf("Box rows %q, want starting for npm test then ready", got)
	}
}
