package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// secondReplica is one more portal on the same database and home as r, once it holds the home.
func (r *tryRig) secondReplica() *tryRig {
	r.t.Helper()
	p, err := assemble(context.Background(), r.cfg)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(p.close)
	p.repos.Refresh(context.Background())
	a := &app{t: r.t, handler: p.handler, dsn: r.app.dsn, key: r.app.key, close: p.close}
	other := &tryRig{editRig: &editRig{t: r.t, gh: r.gh, app: a}, portal: p, git: r.git, cfg: r.cfg}
	eventually(r.t, "the second replica's home", func() bool { return other.homeHeld() != "" })
	return other
}

func (r *tryRig) homeHeld() string {
	r.t.Helper()
	_, after, _ := strings.Cut(r.as(homeWriter).call(get("", "/api/repositories/github.com/example-org/shop-web")).body, `"home_commit":"`)
	commit, _, _ := strings.Cut(after, `"`)
	return commit
}

// pushMissedBy pushes a commit to the home and tells only r of it, so other still holds the commit before.
func (r *tryRig) pushMissedBy(other *tryRig) domain.Commit {
	r.t.Helper()
	pushed, err := r.git.Commit("main", map[string]string{depFile: dependencySpec, prSpecFile: evidenceSpec, majorsFile: majorsSkill})
	if err != nil {
		r.t.Fatal(err)
	}
	r.app.do(signed("push", "push-1", pushBody("refs/heads/main", homePath), hookSecret)).has(r.t, http.StatusAccepted)
	eventually(r.t, "the pushed home on the replica told of it", func() bool { return r.homeHeld() == pushed })
	if other.homeHeld() == pushed {
		r.t.Fatal("the other replica holds the push, so this test shows nothing")
	}
	return domain.Commit(pushed)
}

func tryOfAnEdit(t *testing.T) req {
	t.Helper()
	b, err := json.Marshal(map[string]any{"spec": "Dependency check", "cases": []string{"example-org/shop-web"}, "spec_text": depEdited})
	if err != nil {
		t.Fatal(err)
	}
	return req{method: http.MethodPost, path: "/api/tries", json: true, body: string(b)}
}

func TestATaskStartedOnAReplicaThePushMissedRunsThePushedHome(t *testing.T) {
	t.Parallel()
	first := newTryRig(t)
	second := first.secondReplica()
	pushed := first.pushMissedBy(second)
	h := &hookRig{app: second.app, fake: second.gh, portal: second.portal}
	mia := second.as(homeWriter)
	for _, start := range []struct {
		name string
		by   func()
	}{
		{"a pull request event", func() { h.hook("pr-1", "opened", "5f0e2b19c4d7") }},
		{"a person's Run", func() {
			mia.call(req{method: http.MethodPost, path: "/api/task-specs/Dependency%20check/run", json: true, body: `{"input":"example-org/shop-web"}`}).has(t, http.StatusOK)
		}},
		{"a schedule", func() { h.tick(monday) }},
		{"a Try of the saved task", func() {
			mia.call(tryOfAnEdit(t)).has(t, http.StatusCreated)
		}},
		{"a Try's baseline of the newest home", func() {
			mia.call(req{method: http.MethodPost, path: "/api/tries", json: true, body: `{"spec":"Dependency check","cases":["example-org/shop-web"],"home_ref":"` + string(pushed) + `"}`}).has(t, http.StatusCreated)
		}},
	} {
		before := second.ids()
		start.by()
		ids := newIDs(before, second.ids())
		if len(ids) == 0 {
			t.Errorf("%s started no task", start.name)
		}
		for _, id := range ids {
			if got := h.load(id).HomeCommit; got != pushed {
				t.Errorf("%s started task %s at home %s, want the pushed %s", start.name, id, got.Short(), pushed.Short())
			}
		}
	}
}

func TestAPullRequestEventWhileTheHomesHostIsDownStartsATaskThatPicksItsHomeAtItsFirstStart(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	r.git.Fail(1)
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
	ids := h.hook("pr-1", "opened", "5f0e2b19c4d7").Tasks
	if len(ids) != 1 {
		t.Fatalf("the event started %v, want one task", ids)
	}
	if got := h.load(ids[0]).HomeCommit; got != "" {
		t.Errorf("the task holds home %s, want none until a start reads the home again", got.Short())
	}
	r.git.Fail(1)
	r.as(homeWriter).call(tryOfAnEdit(t)).has(t, http.StatusUnprocessableEntity, "the newest commit of the organisation home could not be read")
}

func lockOn(t *testing.T, a *app, h *homeRepo, id domain.TaskID) *domain.Lock {
	t.Helper()
	tk, err := a.store().Load(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	none := func(context.Context, domain.Repo) (domain.WarmHead, error) { return domain.WarmHead{}, nil }
	l, err := taskLocks(a.store(), h, none)(context.Background(), tk, domain.Lock{Unknown: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestATaskWithNoHomeCommitIsLockedToThePushedHomeOnAReplicaThePushMissed(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	r := newHomeRig(t)
	old := r.commit("main", teamSkills("alpha"))
	h := r.replica("", time.Hour)
	eventually(t, "the first fetch", fetchedAt(h, old))
	pushed := r.commit("main", teamSkills("alpha", "beta"))
	if l := lockOn(t, a, h, a.startTask("Fix the checkout")); string(l.Home) != pushed || l.Unknown["home"] != "" {
		t.Errorf("locked to home %s, unknown %q, want the pushed %s", l.Home, l.Unknown["home"], pushed)
	}
}

func TestATaskStartedWhileTheHomesHostIsDownRunsTheLastHomeAndItsStartRecordSaysWhy(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	r := newHomeRig(t)
	old := r.commit("main", teamSkills("alpha"))
	h := r.replica("", time.Hour)
	eventually(t, "the first fetch", fetchedAt(h, old))
	eventually(t, "the worker to rest", idle(h))
	r.commit("main", teamSkills("alpha", "beta"))
	r.git.Fail(1)
	l := lockOn(t, a, h, a.startTask("Fix the checkout"))
	if string(l.Home) != old || !strings.Contains(l.Unknown["home"], "500") {
		t.Errorf("locked to home %s, unknown %q, want the last one fetched, %s, and why", l.Home, l.Unknown["home"], old)
	}
}

// linkedMachine stores a machine whose link is up, with no runner behind it, so what is queued on it stays queued.
func (r *tryRig) linkedMachine(id domain.RunnerID) {
	r.t.Helper()
	ctx, db, now := context.Background(), r.app.store(), time.Now()
	err := db.AddMachine(ctx, domain.MachineAdd{ID: id, EnrolledBy: "Mia", JoinHash: []byte("h"), JoinExpiresAt: now.Add(time.Hour), CreatedAt: now})
	if err == nil {
		err = db.JoinMachine(ctx, domain.MachineJoin{ID: id, JoinHash: []byte("h"), Name: "host-a", PubKey: []byte("k"), At: now})
	}
	if err == nil {
		_, err = db.NoteLayout(ctx, id, domain.MachineLayoutPerRepo)
	}
	if err == nil {
		_, err = db.Linked(ctx, id, "test", "replica", now)
	}
	if err != nil {
		r.t.Fatal(err)
	}
}

func TestPrepareNowOnAReplicaThePushMissedBuildsThePushedHomeAndThePageAsksGitHubNothing(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	r.linkedMachine("m1")
	held := r.homeHeld()
	pushed, err := r.git.Commit("main", map[string]string{"repos/github.com/example-org/shop-web/patches/a.patch": "diff\n"})
	if err != nil {
		t.Fatal(err)
	}
	mia := r.as(homeWriter)
	mia.call(hx(req{method: http.MethodPost, path: shopBuild})).has(t, http.StatusOK, "Preparing on host-a.")
	rows, err := r.app.store().WarmStates(context.Background(), shopWeb, "m1")
	if err != nil || len(rows) != 1 || rows[0].HomeCommit != domain.Commit(pushed) {
		t.Fatalf("rows %+v, %v, want one at the pushed home %s", rows, err, pushed)
	}
	asked := len(r.git.Requests())
	if got := r.homeHeld(); got != held || len(r.git.Requests()) != asked {
		t.Errorf("the page shows home %s after %d requests to its host, want the held %s and none", got, len(r.git.Requests())-asked, held)
	}
}
