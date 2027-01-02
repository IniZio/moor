package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func (s *script) box(after time.Duration, state domain.BoxState, detail string) *script {
	return s.add(after, domain.KindBox, domain.BoxData{State: state, Detail: detail})
}

const warmLine = "Warm state 3f9a2c from main at 8d1e04f, built 2 days ago"

// lazyUp plays a task that started with no Box: desk up, reader checkout, prompt sent, running at 21s.
func lazyUp() *script {
	return started(&script{id: "145"}).
		note(sec(8), domain.PhaseStarted, "").note(sec(15), domain.PhaseDesk, "build-1").
		note(sec(20), domain.PhaseCheckout, "main at 5f0e2b1").note(sec(21), domain.PhasePrompt, "").
		state(sec(21), domain.Starting, domain.Running, "up")
}

// boxStarting adds the first shell command's Box start at 60s, its warm note and the Box up at 70s.
func boxStarting(s *script) *script {
	return s.box(sec(60), domain.BoxStarting, "").note(sec(60), domain.PhaseWarm, warmLine).
		note(sec(70), domain.PhaseBox, "box:dev").note(sec(72), domain.PhaseCheckout, "main at 5f0e2b1")
}

func boxReady(s *script) *script {
	return boxStarting(s).note(sec(75), domain.PhaseSetupRunning, "make setup").
		note(sec(100), domain.PhaseSetup, "make setup\ninstalled 41 packages").box(sec(101), domain.BoxReady, "")
}

func names(steps []stepView) []string {
	var out []string
	for _, s := range steps {
		out = append(out, s.Name)
	}
	return out
}

func TestATaskWithNoBoxSetsUpTheDeskAndShowsNoBox(t *testing.T) {
	v := buildRun(taskIn("145", domain.Running), lazyUp().rows, start.Add(min2(2, 0)))
	want := "Wait for a host|Start the containers|Desk ready|Check out example-org/shop-web|Send the prompt"
	if got := strings.Join(names(partOf(t, v, "setup").Steps), "|"); got != want {
		t.Fatalf("set up steps %q, want %q", got, want)
	}
	if len(mainSteps(v)) != 0 {
		t.Fatalf("a task with no Box shows %+v", mainSteps(v))
	}
	var html strings.Builder
	if err := ledger(v).Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html.String(), "Box") {
		t.Errorf("the activity of a task with no Box names one: %s", html.String())
	}
}

func TestABoxStartedByACommandLeavesSetUpAsItWas(t *testing.T) {
	v := buildRun(taskIn("145", domain.Running), boxReady(lazyUp()).rows, start.Add(min2(3, 0)))
	if got := strings.Join(names(partOf(t, v, "setup").Steps), "|"); strings.Contains(got, "Box") || strings.Contains(got, "setup line") {
		t.Fatalf("set up steps %q name the Box", got)
	}
	if st := partOf(t, v, "setup").Steps[1]; strings.Join(st.Log, "/") != "images already on the host" {
		t.Errorf("the containers step shows %q, want no warm line", st.Log)
	}
	if v.Facts.Ref != "main" || v.Facts.Commit != "5f0e2b1" {
		t.Errorf("facts %+v", v.Facts)
	}
}

func TestTheBoxShowsUnderAgentWithItsWarmStateAndSetupLine(t *testing.T) {
	v := buildRun(taskIn("145", domain.Running), boxReady(lazyUp()).rows, start.Add(min2(3, 0)))
	if len(mainSteps(v)) != 2 {
		t.Fatalf("Box rows %+v, want the Box line and the setup step", mainSteps(v))
	}
	if b := mainSteps(v)[0]; b.Name != "Box ready after 41s" || b.Mark != domain.GroupDone || strings.Join(b.Log, "/") != warmLine {
		t.Errorf("the Box line is %+v", b)
	}
	if st := mainSteps(v)[1]; st.Name != setupStepName || st.Mark != domain.GroupDone || strings.Join(st.Log, "/") != "make setup/installed 41 packages" {
		t.Errorf("the setup step is %+v", st)
	}
	if got := setupJSONOf(v); got == nil || got.State != "done" || got.Line != "make setup" {
		t.Errorf("the snapshot's setup is %+v", got)
	}
	var html strings.Builder
	if err := ledger(v).Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html.String(), "Box ready after 41s") || !strings.Contains(html.String(), "installed 41 packages") {
		t.Errorf("the activity does not show the Box: %s", html.String())
	}
}

func TestTheBoxLineSaysEachStateInOnePlainLine(t *testing.T) {
	stopped := boxReady(lazyUp()).state(sec(200), domain.Running, domain.Done, "published").box(sec(201), domain.BoxStopped, "")
	failed := lazyUp().box(sec(60), domain.BoxStarting, "").box(sec(80), domain.BoxFailed, "pull registry.example.org/box:9: not found")
	cases := []struct {
		name  string
		state domain.State
		s     *script
		line  string
		mark  domain.StateGroup
	}{
		{"starting", domain.Running, boxStarting(lazyUp()), "Box starting", domain.GroupRunning},
		{"ready", domain.Running, boxReady(lazyUp()), "Box ready after 41s", domain.GroupDone},
		{"failed", domain.Running, failed, "Box start failed: pull registry.example.org/box:9: not found", domain.GroupFailed},
		{"stopped", domain.Done, stopped, "Box stopped", domain.GroupCancelled},
	}
	for _, c := range cases {
		v := buildRun(taskIn("145", c.state), c.s.rows, start.Add(min2(5, 0)))
		if len(mainSteps(v)) == 0 || mainSteps(v)[0].Name != c.line || mainSteps(v)[0].Mark != c.mark {
			t.Errorf("%s: Box rows %+v, want %q marked %s", c.name, mainSteps(v), c.line, c.mark)
		}
	}
}

func TestTheContainersLineOfATaskThatNeverStartedABoxHasNoBoxClause(t *testing.T) {
	ended := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	done := domain.Task{State: domain.Done, EndedAt: ended, KeepUntil: ended.Add(24 * time.Hour)}
	none := lazyUp().rows
	stopped := boxReady(lazyUp()).box(sec(300), domain.BoxStopped, "").rows
	noneState, _ := domain.BoxStateOf(none)
	stoppedState, _ := domain.BoxStateOf(stopped)
	if got := containersLine(done, false, ended.Add(time.Hour), noneState); got != "Containers kept until Nov 30, 09:00 for follow-up." {
		t.Errorf("no Box: %q", got)
	}
	if got := containersLine(done, false, ended.Add(time.Hour), stoppedState); got != "Box stopped. It starts again when you send a message. Containers kept until Nov 30, 09:00 for follow-up." {
		t.Errorf("a stopped Box: %q", got)
	}
}

type fakeBoxes struct {
	token string
	reply wire.BoxAnswer
	err   error
	// errs answer the first starts, one each, before err does.
	errs    []error
	asked   []domain.TaskID
	names   []domain.BoxName
	fresh   []bool
	stopped []domain.BoxName
	boxes   []domain.NamedBox
	reasons []string
	// commands are the execs started, execAsks each wait and kill, answered with result after execWait.
	commands []string
	execAsks []string
	result   wire.BoxExecResult
	execWait time.Duration
	execErr  error
	// starts are the execs asked for, startErrs what cuts the first of them, one each.
	starts    []domain.ExecStart
	startErrs []error
}

func (b *fakeBoxes) VerifyTask(_ domain.TaskID, token string) bool { return token == b.token }

func (b *fakeBoxes) EnsureBox(_ context.Context, id domain.TaskID, name domain.BoxName, fresh bool, reason string) (wire.BoxAnswer, error) {
	b.asked, b.names, b.fresh, b.reasons = append(b.asked, id), append(b.names, name), append(b.fresh, fresh), append(b.reasons, reason)
	if len(b.errs) > 0 {
		err := b.errs[0]
		b.errs = b.errs[1:]
		return wire.BoxAnswer{}, err
	}
	return b.reply, b.err
}

func (b *fakeBoxes) StopBox(_ context.Context, id domain.TaskID, name domain.BoxName) error {
	b.asked, b.stopped = append(b.asked, id), append(b.stopped, name)
	return b.err
}

func (b *fakeBoxes) BoxesOf(context.Context, domain.TaskID) ([]domain.NamedBox, error) {
	return b.boxes, b.err
}

type holderTerms struct {
	sessionless
	holder string
}

func (h holderTerms) TermHolder(context.Context, domain.TaskID) (string, bool, error) {
	return h.holder, h.holder == "", nil
}

func boxServer(t *testing.T, b *fakeBoxes, holder string) http.Handler {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{Boxes: b, Terms: holderTerms{holder: holder}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Done}}})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func askBox(h http.Handler, path, auth string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, path, nil)
	if auth != "" {
		r.Header.Set("Authorization", "Bearer "+auth)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestTheDeskAsksForItsBoxWithTheTasksTokenAndGetsWhatTheStartCameTo(t *testing.T) {
	b := &fakeBoxes{token: "task.ok", reply: wire.BoxAnswer{Box: "started", Restarted: true}}
	h := boxServer(t, b, "")
	if w := askBox(h, "/internal/tasks/7/box", "task.other"); w.Code != http.StatusUnauthorized || len(b.asked) != 0 {
		t.Fatalf("another token: %d, %d starts", w.Code, len(b.asked))
	}
	w := askBox(h, "/internal/tasks/7/box", "task.ok")
	var got wire.BoxAnswer
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || got != b.reply {
		t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
	b.reply = wire.BoxAnswer{Box: "failed", Reason: "pull registry.example.org/box:9: not found"}
	if w := askBox(h, "/internal/tasks/7/box", "task.ok"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "pull registry.example.org/box:9: not found") {
		t.Fatalf("a failed start: %d %s", w.Code, w.Body.String())
	}
}

func TestABoxAskedOfATaskWithNoSessionSaysWhy(t *testing.T) {
	b := &fakeBoxes{token: "task.ok", err: domain.ErrNoSession}
	w := askBox(boxServer(t, b, ""), "/internal/tasks/7/box", "task.ok")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "It is done.") {
		t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
	b.err = errors.New("box of 7: still starting: context deadline exceeded")
	if w := askBox(boxServer(t, b, ""), "/internal/tasks/7/box", "task.ok"); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("a start cut short: %d %s", w.Code, w.Body.String())
	}
}

func TestABoxAskedOfAReplicaWithoutTheLinkHopsToTheOneThatHoldsIt(t *testing.T) {
	far := &fakeBoxes{reply: wire.BoxAnswer{Box: "running"}}
	holder := httptest.NewServer(boxServer(t, far, ""))
	defer holder.Close()
	near := &fakeBoxes{token: "task.ok"}
	w := askBox(boxServer(t, near, holder.URL), "/internal/tasks/7/box", "task.ok")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "running") || len(far.asked) != 1 || len(near.asked) != 0 {
		t.Fatalf("got %d %s; the holder started %d, this replica %d", w.Code, w.Body.String(), len(far.asked), len(near.asked))
	}
	if w := askBox(boxServer(t, far, ""), "/internal/box/7", "task.ok"); w.Code != http.StatusUnauthorized {
		t.Fatalf("the hop target took a task token: %d", w.Code)
	}
}

type slowBoxes struct {
	*fakeBoxes
	wait time.Duration
}

func (b slowBoxes) EnsureBox(ctx context.Context, id domain.TaskID, name domain.BoxName, fresh bool, reason string) (wire.BoxAnswer, error) {
	time.Sleep(b.wait)
	return b.fakeBoxes.EnsureBox(ctx, id, name, fresh, reason)
}

// timedServer serves h as the portal does, with read and write timeouts far shorter than a Box start. Its header
// timeout stays the portal's, as a fresh connection whose request reaches a loaded runner late is a stall, not a slow client,
// and so does its idle timeout, as a pooled connection a loaded client reuses late would meet EOF on a POST.
func timedServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.Config = HTTPServer(h, t.Context(), 100*time.Millisecond)
	srv.Config.ReadHeaderTimeout = RequestDeadline / 3
	srv.Config.IdleTimeout = 4 * RequestDeadline
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

// deadlineServer reads a request as long as the portal does.
func deadlineServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.Config = HTTPServer(h, t.Context(), RequestDeadline)
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

func TestABoxStartLongerThanTheServersTimeoutsStillAnswersHereAndAcrossAHop(t *testing.T) {
	far := slowBoxes{&fakeBoxes{reply: wire.BoxAnswer{Box: wire.BoxStarted}}, 600 * time.Millisecond}
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{Boxes: far, Terms: holderTerms{}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running}}})
	if err != nil {
		t.Fatal(err)
	}
	holder := timedServer(t, h)
	near := slowBoxes{&fakeBoxes{token: "task.ok"}, 600 * time.Millisecond}
	nh, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{Boxes: near, Terms: holderTerms{holder: holder.URL}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running}}})
	if err != nil {
		t.Fatal(err)
	}
	here := slowBoxes{&fakeBoxes{token: "task.ok", reply: wire.BoxAnswer{Box: wire.BoxStarted}}, 600 * time.Millisecond}
	hh, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{Boxes: here, Terms: holderTerms{}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running}}})
	if err != nil {
		t.Fatal(err)
	}
	for name, srv := range map[string]*httptest.Server{"here": timedServer(t, hh), "across a hop": timedServer(t, nh)} {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/internal/tasks/7/box", nil)
		req.Header.Set("Authorization", "Bearer task.ok")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var got wire.BoxAnswer
		err = json.NewDecoder(resp.Body).Decode(&got)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || err != nil || got.Box != wire.BoxStarted {
			t.Errorf("%s: %s, %+v, %v", name, resp.Status, got, err)
		}
	}
}

func TestAFailedSetupLineEndsItsStepFailedWithItsTailAndTheBoxReady(t *testing.T) {
	s := boxStarting(lazyUp()).note(sec(75), domain.PhaseSetupRunning, "make setup").
		note(sec(90), domain.PhaseSetupFailed, "make setup\nin the Box: no such package: left-pad").box(sec(91), domain.BoxReady, "")
	v := buildRun(taskIn("145", domain.Running), s.rows, start.Add(min2(5, 0)))
	if len(mainSteps(v)) != 2 {
		t.Fatalf("Box rows %+v, want the Box line and the setup step", mainSteps(v))
	}
	if st := mainSteps(v)[1]; st.Name != setupStepName || st.Mark != domain.GroupFailed || strings.Join(st.Log, "/") != "make setup/in the Box: no such package: left-pad" {
		t.Errorf("the setup step is %+v", st)
	}
	if got := setupJSONOf(v); got == nil || got.State != string(domain.GroupFailed) {
		t.Errorf("the snapshot's setup is %+v", got)
	}
}
