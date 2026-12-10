package answer_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/IniZio/moor/internal/answer"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
)

// outage is a poster whose source is down until a time. With made, the comment of a failed post is there all the same.
type outage struct {
	*poster
	until time.Time
	after time.Duration
	made  bool
	tries []time.Duration
	began time.Time
}

func (o *outage) Writer(context.Context) (answer.Writer, error) { return o, nil }

func (o *outage) Post(ctx context.Context, t domain.DeliveryTarget, body string) (string, error) {
	o.tries = append(o.tries, time.Since(o.began))
	if !time.Now().Before(o.until) {
		return o.poster.Post(ctx, t, body)
	}
	if o.made {
		_, _ = o.poster.Post(ctx, t, body)
	}
	return "", &domain.SourceError{Reason: "GitHub answered 503", Down: true, After: o.after, Err: errors.New("POST comments: 503")}
}

func downFor(t *testing.T, d time.Duration) (*rig, *outage) {
	t.Helper()
	r := newRig(t)
	o := &outage{poster: r.poster, until: time.Now().Add(d), began: time.Now()}
	r.svc = r.serviceOn(o)
	return r, o
}

func (r *rig) serviceOn(p answer.Poster) *answer.Service {
	return answer.New(answer.Deps{Tasks: r.tasks, Reads: r.mem, Deliveries: r.rows, Posters: map[domain.EventSource]answer.Poster{"forge": p}, Clock: tasktest.NewClock(time.Now())})
}

func (r *rig) turnEnds(id domain.TaskID) {
	r.t.Helper()
	if _, err := r.tasks.Report(context.Background(), id, task.Report{Kind: task.TurnEnded, Run: 1, Turn: 1}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) sweep() {
	r.t.Helper()
	if err := r.svc.Sweep(context.Background(), r.mem); err != nil {
		r.t.Fatal(err)
	}
}

func TestADeliveryOutlastsAShortOutageWithGrowingPauses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, o := downFor(t, 20*time.Second)
		id := r.running("evidence")
		if err := r.publish(id, "d1", "all passed"); err != nil {
			t.Fatal(err)
		}
		if r.state(id) != domain.Done || len(r.poster.comments) != 1 {
			t.Errorf("state %s, %d comments", r.state(id), len(r.poster.comments))
		}
		for i := 2; i < len(o.tries); i++ {
			if o.tries[i]-o.tries[i-1] <= o.tries[i-1]-o.tries[i-2] {
				t.Errorf("tries at %v, want growing pauses", o.tries)
			}
		}
	})
}

func TestADeliveryIsNotTriedBeforeTheSourceSaysSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, o := downFor(t, 40*time.Second)
		o.after = 45 * time.Second
		id := r.running("evidence")
		if err := r.publish(id, "d1", "all passed"); err != nil {
			t.Fatal(err)
		}
		if len(o.tries) != 2 || o.tries[1] != 45*time.Second {
			t.Errorf("tries at %v, want the second at 45s", o.tries)
		}
	})
}

func TestAPostThatWentThroughDespiteItsErrorIsNotDoubled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, o := downFor(t, time.Second)
		o.made = true
		id := r.running("evidence")
		if err := r.publish(id, "d1", "all passed"); err != nil {
			t.Fatal(err)
		}
		if r.state(id) != domain.Done || len(r.poster.comments) != 1 || r.poster.creates != 1 {
			t.Errorf("state %s, %d comments, %d creates", r.state(id), len(r.poster.comments), r.poster.creates)
		}
	})
}

func TestALongOutageEndsTheTaskOnlyOnceTheAgentIsDone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, o := downFor(t, time.Hour)
		id := r.running("evidence")
		if err := r.publish(id, "d1", "all passed"); err == nil || !strings.Contains(err.Error(), "503") {
			t.Fatalf("err %v", err)
		}
		if took := time.Since(o.began); took < 45*time.Second || took > 75*time.Second {
			t.Errorf("tried for %s, want about a minute", took)
		}
		r.sweep()
		if n := len(o.tries); r.state(id) != domain.Delivering {
			t.Fatalf("state %s after %d tries while the agent works", r.state(id), n)
		}
		r.turnEnds(id)
		r.sweep()
		if r.state(id) != domain.Failed {
			t.Errorf("state %s", r.state(id))
		}
	})
}

func TestASweepPostsWhatAStoppedPortalLeftUnposted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, o := downFor(t, 5*time.Minute)
		id := r.running("evidence")
		ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if _, err := r.tasks.Publish(ctx, id, task.PublishInput{Line: "all passed", EntryURL: "https://results.example/d1", Digest: "d1"}); err != nil {
			t.Fatal(err)
		}
		r.turnEnds(id)
		if err := r.svc.Sweep(ctx, r.mem); err != nil {
			t.Fatal(err)
		}
		if r.state(id) != domain.Delivering {
			t.Fatalf("state %s after a portal stopped amid its tries, want delivering", r.state(id))
		}
		time.Sleep(time.Until(o.until))
		r.svc = r.serviceOn(o)
		r.sweep()
		if r.state(id) != domain.Done || len(r.poster.comments) != 1 {
			t.Errorf("state %s, %d comments", r.state(id), len(r.poster.comments))
		}
	})
}

func TestATaskSupersededAmidTheTriesPostsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, _ := downFor(t, 10*time.Second)
		id := r.running("evidence")
		go func() {
			time.Sleep(5 * time.Second)
			_, _ = r.tasks.Cancel(context.Background(), id)
		}()
		if err := r.publish(id, "d1", "all passed"); err == nil {
			t.Error("no error")
		}
		if r.state(id) != domain.Cancelled || len(r.poster.comments) != 0 {
			t.Errorf("state %s, %d comments", r.state(id), len(r.poster.comments))
		}
	})
}

func TestTheCheckSaysTheCommentIsMissingUntilItIsPostedAgain(t *testing.T) {
	cr := newCheckRig(t)
	id := cr.queued("evidence", "")
	cr.start(id)
	cr.poster.failNext = &domain.SourceError{Reason: "GitHub answered 403", Err: errors.New("403")}
	if err := cr.publish(id, "d1", "pass: 8 passed"); err == nil {
		t.Fatal("no error")
	}
	cr.turnEnds(id)
	cr.poster.failNext = &domain.SourceError{Reason: "GitHub answered 403", Err: errors.New("403")}
	cr.sweep()
	if cr.state(id) != domain.Failed {
		t.Fatalf("state %s", cr.state(id))
	}
	cr.wantVerdict(t, domain.CheckNeutral, "the comment could not be posted: GitHub answered 403", "d1")
	cr.poster.failNext = errors.New("still down")
	if _, err := cr.svc.Repost(context.Background(), id); err == nil || cr.state(id) != domain.Failed {
		t.Fatalf("a failed second post: %v, state %s", err, cr.state(id))
	}
	if _, err := cr.svc.Repost(context.Background(), id); err != nil || cr.state(id) != domain.Done || len(cr.poster.comments) != 1 {
		t.Fatalf("%v, state %s, %d comments", err, cr.state(id), len(cr.poster.comments))
	}
	cr.wantVerdict(t, domain.CheckSuccess, "8 passed", "d1")
}
