package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// backLinks holds no link for its first away looks, then every link here. A negative away never ends.
type backLinks struct {
	heldLinks
	away int
}

func (l *backLinks) TermHolder(context.Context, domain.TaskID) (string, bool, error) {
	if l.away == 0 {
		return "", true, nil
	}
	l.away--
	return "", false, fmt.Errorf("terminal: %w", domain.ErrLinkMoving)
}

type heardHost struct {
	MachineService
	ago time.Duration
}

func (h heardHost) Machines(context.Context) ([]domain.Machine, error) {
	return []domain.Machine{{ID: "m1", Name: "engine-03", PubKey: []byte{1}, HeardAt: time.Now().Add(-h.ago)}}, nil
}

func restarting(l *backLinks, wait time.Duration) func(*Config, *Deps) {
	return func(c *Config, d *Deps) {
		c.RelinkWait, d.Machines, d.Terms, d.SSH = wait, heardHost{ago: 20 * time.Second}, l, l
	}
}

func TestAnExecInAHeldBoxWaitsOutItsHostsRestartAndStartsOnce(t *testing.T) {
	for _, state := range []domain.HeldBoxState{domain.HeldBoxRunning, domain.HeldBoxAsleep} {
		_, b, srv := personExec(t, state, ended, restarting(&backLinks{away: 2}, 10*time.Second))
		text, isErr := asPerson(t, srv, "mia.session", "box_exec", map[string]any{"name": "api", "command": "make"})
		if isErr || !strings.HasPrefix(text, "hi\n") || !slices.Equal(b.commands, []string{"make"}) {
			t.Errorf("%s: error %v, %q, started %q", state, isErr, text, b.commands)
		}
	}
}

func TestAnExecWaitAndAKillInAHeldBoxWaitOutItsHostsRestart(t *testing.T) {
	for _, tool := range []string{"box_exec_wait", "box_exec_kill"} {
		_, _, srv := personExec(t, domain.HeldBoxRunning, ended, restarting(&backLinks{away: 2}, 10*time.Second))
		if text, isErr := asPerson(t, srv, "mia.session", tool, map[string]any{"name": "api", "exec": 4}); isErr || !strings.HasPrefix(text, "hi\n") {
			t.Errorf("%s: error %v, %q", tool, isErr, text)
		}
	}
}

func TestAnExecInAHeldBoxWhoseHostStaysAwaySaysSoAndThatNothingStarted(t *testing.T) {
	for _, c := range []struct {
		name string
		ago  time.Duration
		wait time.Duration
		want string
	}{
		{"away for long", time.Hour, time.Minute, "Box api cannot be entered now, since its host engine-03 is away.\n"},
		{"still restarting", 20 * time.Second, 300 * time.Millisecond, "Box api cannot be entered yet, since its host engine-03 is restarting. Try again in a minute.\n"},
	} {
		_, b, srv := personExec(t, domain.HeldBoxRunning, ended, restarting(&backLinks{away: -1}, c.wait), func(_ *Config, d *Deps) { d.Machines = heardHost{ago: c.ago} })
		began := time.Now()
		text, isErr := asPerson(t, srv, "mia.session", "box_exec", map[string]any{"name": "api", "command": "make"})
		if !isErr || text != c.want || len(b.commands) != 0 {
			t.Errorf("%s: error %v, %q, started %q, want %q", c.name, isErr, text, b.commands, c.want)
		}
		if took := time.Since(began); took > 10*time.Second {
			t.Errorf("%s: answered after %s", c.name, took)
		}
	}
}

func TestAnExecAskedOfAReplicaThatLostTheLinkIsAskedAgain(t *testing.T) {
	_, far, holder := personExec(t, domain.HeldBoxRunning, ended, restarting(&backLinks{away: 2}, time.Second))
	_, near, srv := personExec(t, domain.HeldBoxRunning, ended, restarting(nil, 10*time.Second), func(_ *Config, d *Deps) { d.Terms = farTerms{holder: holder.URL} })
	text, isErr := asPerson(t, srv, "mia.session", "box_exec", map[string]any{"name": "api", "command": "make"})
	if isErr || !strings.HasPrefix(text, "hi\n") || !slices.Equal(far.commands, []string{"make"}) || len(near.commands) != 0 {
		t.Errorf("error %v, %q, started %q there and %q here", isErr, text, far.commands, near.commands)
	}
}

// The other replica may have sent the command to the host before its answer was lost, so every later ask is a repeat with
// the first's token, which starts nothing twice.
func TestAnExecWhoseAnswerIsLostOnTheWayIsStartedOnceThenOnlyRepeated(t *testing.T) {
	asks := make(chan execAsk, 1000)
	holder := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var a execAsk
		_ = json.NewDecoder(r.Body).Decode(&a)
		asks <- a
		panic(http.ErrAbortHandler)
	}))
	defer holder.Close()
	for _, name := range []string{"api", "t41"} {
		_, _, srv := personExec(t, domain.HeldBoxRunning, ended, restarting(nil, 2*time.Second), func(_ *Config, d *Deps) { d.Terms = farTerms{holder: holder.URL} })
		text, isErr := asPerson(t, srv, "mia.session", "box_exec", map[string]any{"name": name, "command": "make"})
		first := <-asks
		if !isErr || first.Op != "start" || len(asks) == 0 || !strings.Contains(text, "the command may have started") || !strings.Contains(text, first.Token) {
			t.Errorf("%s: error %v, %q after %+v and %d more asks", name, isErr, text, first, len(asks))
		}
		for len(asks) > 0 {
			if a := <-asks; a != (execAsk{Op: "repeat", Command: "make", Token: first.Token}) {
				t.Errorf("%s: then asked %+v, want a repeat of %+v", name, a, first)
			}
		}
	}
}

// cutWait is a desk's Boxes whose first wait loses its link after it ran longer than the bound on a relink.
type cutWait struct {
	*fakeBoxes
	cut bool
}

func (c *cutWait) BoxExecWait(ctx context.Context, id domain.TaskID, name domain.BoxName, n, seconds int) (wire.BoxExecResult, error) {
	if !c.cut {
		c.cut = true
		time.Sleep(600 * time.Millisecond)
		return wire.BoxExecResult{}, errors.New("the link closed")
	}
	return c.fakeBoxes.BoxExecWait(ctx, id, name, n, seconds)
}

func TestAWaitCutByItsHostsRestartGoesOnHoweverLongItRan(t *testing.T) {
	_, b, srv := personExec(t, domain.HeldBoxRunning, ended, restarting(&backLinks{}, 500*time.Millisecond), func(_ *Config, d *Deps) {
		d.Boxes = &cutWait{fakeBoxes: d.Boxes.(*fakeBoxes)}
	})
	text, isErr := asPerson(t, srv, "mia.session", "box_exec", map[string]any{"name": "api", "command": "make"})
	if isErr || !strings.HasPrefix(text, "hi\n") || len(b.commands) != 1 {
		t.Errorf("error %v, %q, started %q", isErr, text, b.commands)
	}
}

type awayKeeper struct {
	*heldKeeper
	away int
}

func (k *awayKeeper) MakeBox(ctx context.Context, owner domain.Person, name string) (domain.Box, error) {
	if k.away != 0 {
		k.away--
		return domain.Box{}, fmt.Errorf("make Box: %w: %w", domain.BoxRefusal("engine-03 is restarting."), domain.ErrLinkMoving)
	}
	return k.heldKeeper.MakeBox(ctx, owner, name)
}

func TestANewBoxWaitsOutItsHostsRestart(t *testing.T) {
	for _, c := range []struct {
		away int
		want string
	}{{2, "web"}, {-1, "engine-03 is restarting."}} {
		k := &awayKeeper{heldKeeper: miasBox(domain.HeldBoxRunning), away: c.away}
		srv := newPersonRig().toolPortal(t, func(cfg *Config, d *Deps) {
			cfg.RelinkWait, d.HeldBoxes, d.BoxList = time.Second, k, boxesOf{}
		})
		if text, isErr := asPerson(t, srv, "mia.session", "box_new", map[string]any{"name": "web", "wait_seconds": 0}); isErr != (c.away < 0) || !strings.Contains(text, c.want) {
			t.Errorf("box_new after %d: error %v, %q, want %q", c.away, isErr, text, c.want)
		}
		k.away = c.away
		if code, text := status(t, http.MethodPost, srv.URL, "mia.session", "/api/boxes", `{"name":"web"}`); (code != http.StatusCreated) != (c.away < 0) || !strings.Contains(text, c.want) {
			t.Errorf("POST /api/boxes after %d: %d %q, want %q", c.away, code, text, c.want)
		}
	}
}

func TestANewBoxThatWaitsLongerThanTheServersDeadlineIsStillAnswered(t *testing.T) {
	h, err := New(Config{UserHeader: "X-User", RelinkWait: 10 * time.Second}, Deps{BoxList: boxTasks, Machines: heardHost{}, HeldBoxes: &awayKeeper{heldKeeper: &heldKeeper{}, away: 4}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Config = HTTPServer(h, context.Background(), 300*time.Millisecond)
	srv.Start()
	defer srv.Close()
	r, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/boxes", strings.NewReader(`{"name":"web"}`))
	r.Header.Set("X-User", "kai@example.com")
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatalf("no answer after a wait past the deadline: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated {
		t.Errorf("answered %s, want the Box made", resp.Status)
	}
}

func TestSSHIntoABoxWaitsOutItsHostsRestart(t *testing.T) {
	l := &backLinks{away: 2}
	h, err := New(Config{UserHeader: "X-User", RelinkWait: 10 * time.Second}, Deps{BoxList: boxTasks, Machines: heardHost{}, HeldBoxes: kaisBox(), Terms: l, SSH: l})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	carriesSSH(t, srv.URL, "")
	if len(l.asked) != 1 {
		t.Errorf("carried ssh into %v, want once", l.asked)
	}
}
