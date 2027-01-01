package answer_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/answer"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task/tasktest"
)

// watchPoster says a section's Screen link in its body, and keeps every body it is given.
type watchPoster struct {
	*poster
	bodies []string
}

func (p *watchPoster) Body(d domain.Delivery) string {
	out := "answer"
	for spec, s := range d.Sections {
		out += "|" + string(spec) + ":" + s.Line + "@" + s.Watch
	}
	return out
}

func (p *watchPoster) Writer(context.Context) (answer.Writer, error) { return p, nil }

func (p *watchPoster) Post(ctx context.Context, t domain.DeliveryTarget, body string) (string, error) {
	p.bodies = append(p.bodies, body)
	return p.poster.Post(ctx, t, body)
}

func (p *watchPoster) Edit(ctx context.Context, t domain.DeliveryTarget, id, body string) error {
	p.bodies = append(p.bodies, body)
	return p.poster.Edit(ctx, t, id, body)
}

func watchRig(t *testing.T, boxRows []domain.EventRow) (*rig, *watchPoster) {
	t.Helper()
	r := newRig(t)
	p := &watchPoster{poster: r.poster}
	r.svc = answer.New(answer.Deps{
		Tasks: r.tasks, Reads: r.mem, Deliveries: r.rows, Posters: map[domain.EventSource]answer.Poster{"forge": p},
		Clock: tasktest.NewClock(time.Now()), PublicURL: "https://moor.example/",
		BoxRows: func(context.Context, domain.TaskID) ([]domain.EventRow, error) { return boxRows, nil },
	})
	r.tasks.NotifyMoved(func(ctx context.Context, tk domain.Task, from domain.State) { _ = r.svc.Moved(ctx, tk, from) })
	return r, p
}

var readyBox = []domain.EventRow{{Kind: domain.KindBox, Data: []byte(`{"state":"ready"}`)}}

func TestTheCommentLinksTheScreenWhileTheTaskLivesAndDropsItWhenTheTaskEnds(t *testing.T) {
	r, p := watchRig(t, readyBox)
	id := r.running("evidence")
	if err := r.publish(id, "d1", "all passed"); err != nil {
		t.Fatal(err)
	}
	if r.state(id) != domain.Done {
		t.Fatalf("the task is %s, want done", r.state(id))
	}
	if len(p.bodies) < 2 {
		t.Fatalf("%d writes of the comment, want the publish and the end", len(p.bodies))
	}
	first, last := p.bodies[0], p.bodies[len(p.bodies)-1]
	if !strings.Contains(first, "@https://moor.example/tasks/"+string(id)+"/screen") {
		t.Errorf("the comment written while the task lived is %q, want its Screen link", first)
	}
	if strings.Contains(last, "@h") || !strings.Contains(last, "evidence:all passed@") {
		t.Errorf("the comment after the task ended is %q, want the report and no link", last)
	}
}

func TestTheCommentLinksNoScreenForATaskWithNoBox(t *testing.T) {
	r, p := watchRig(t, nil)
	id := r.running("evidence")
	if err := r.publish(id, "d1", "all passed"); err != nil {
		t.Fatal(err)
	}
	for _, b := range p.bodies {
		if strings.Contains(b, "@h") {
			t.Errorf("the comment %q links a Screen the task has no Box for", b)
		}
	}
}
