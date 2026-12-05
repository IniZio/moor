package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func TestOnlyATaskLockedWithThisReleasesDeskHasItsPromptTyped(t *testing.T) {
	keep := func(_ context.Context, _ domain.Task, l domain.Lock) (*domain.Lock, error) { return &l, nil }
	if !startLocked(t, wire.ProtoTypedPrompt, keep).TypePrompt {
		t.Error("a task locked now is launched with its prompt, which its desk's harness no longer reads")
	}
	if startOn(t, wire.ProtoTypedPrompt, domain.Lock{Images: domain.LockImages{Desk: "registry.example.org/desk:6"}}).TypePrompt {
		t.Error("a task locked to an older desk is typed its prompt, which its harness already took at launch")
	}
}

func TestANewTaskOnARunnerBeforeTypedPromptsTakesItsPromptAtLaunchForGood(t *testing.T) {
	var kept domain.Lock
	keep := func(_ context.Context, _ domain.Task, l domain.Lock) (*domain.Lock, error) { kept = l; return &l, nil }
	if startLocked(t, wire.ProtoTypedPrompt-1, keep).TypePrompt {
		t.Error("a runner before term.tools is sent a field it refuses")
	}
	if kept.PromptTyped {
		t.Error("a task first started on a runner before term.tools is recorded as typed, so no runner of its protocol may start it again")
	}
}
