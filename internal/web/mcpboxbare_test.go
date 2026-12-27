package web

import (
	"regexp"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// A Box of a task that keeps a tree per repository and has none of its own repository, as a thread's task on the home
// has, says it holds no checkout of a repository. Its setup line, if any, is the home's, as on develop.
func TestBoxStartSaysABoxHoldsNoCheckoutWhenTheTaskHasNoTreeOfItsRepository(t *testing.T) {
	home := domain.Repo{Host: "github.com", Path: "acme/home"}
	bare := domain.Task{ID: "7", State: domain.Running, Repo: home, Lock: &domain.Lock{Layout: domain.LayoutPerRepo}}
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret", BoxProgress: 20 * time.Millisecond, RelinkWait: 300 * time.Millisecond}, Deps{
		Boxes: &fakeBoxes{reply: wire.BoxAnswer{Box: wire.BoxStarted, Tree: "/workspace"}}, TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{},
		Terms: holderTerms{}, Tasks: oneTask{t: bare},
	})
	if err != nil {
		t.Fatal(err)
	}
	text, isErr := callTool(t, timedServer(t, h), "box_start", map[string]any{"name": "web"})
	if isErr || !regexp.MustCompile(`^web ready in \d+\.\ds, /workspace\nIt holds no checkout of a repository\.\n$`).MatchString(text) {
		t.Errorf("error %v, text %q, want the line that says it holds no checkout", isErr, text)
	}
}
