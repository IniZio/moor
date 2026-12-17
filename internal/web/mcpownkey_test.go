package web

import (
	"context"
	"fmt"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// keyless refuses every start as the task service does for a person with no key for the agent.
type keyless struct{ TaskStarter }

func (keyless) StartByPerson(context.Context, task.StartInput) (task.Outcome, error) {
	return task.Outcome{}, fmt.Errorf("start: %w", &domain.MissingKeyError{Agent: "claude", Key: "anthropic"})
}

func TestTheStartToolRefusesAStartWithoutYourKeyNamingTheKeyAndWhereToSetIt(t *testing.T) {
	g := newPersonRig()
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{
		SignIn: fakeSignIn{g: g}, Services: fakeServices{}, Tasks: fakeTasks{g: g}, Start: keyless{}, Repos: fakeRepos{},
		TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{}, Terms: g.kb, Forge: &fakeForge{},
		Asks: g.asks, Act: liveSteer{g: g}, TaskSpecs: g.specs,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := timedServer(t, h)
	text, isErr := asPerson(t, srv, "mia.session", "task_start", map[string]any{"repository": "example-org/shop-web", "prompt": "Add a coupon field"})
	want := "Not started: claude needs your own anthropic key. Set it at /settings/keys?set=anthropic.\n"
	if !isErr || text != want {
		t.Errorf("error %v, %q; want %q", isErr, text, want)
	}
	if n := len(g.mem.Tasks()); n != 0 {
		t.Errorf("a refused start made %d tasks", n)
	}
}
