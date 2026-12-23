package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// tryKey is the key the seeded Try is started with, so a second run of devseed finds it and adds nothing.
const tryKey = "devseed-try"

// The made-up Try of the page mocks: the Regression check on two pull requests of a repository, once at a home ref and
// once at the baseline, in which each arm's tasks made things on their copies of GitHub.
const (
	tryOwn     = "example-org/school-web"
	tryHome    = "example-org/team-home"
	tryBilling = "acme/billing-api"
	tryModel   = "claude-sonnet-4-5"
	// tryHomeCommit is the home commit the arms run at.
	tryHomeCommit = "4e1a9c2b7f"
)

// tryLane is one arm's tasks, played on a clock of their own so the arms of a Try start together and each task carries
// the times a real run would have given it.
type tryLane struct {
	clk *handClock
	svc *task.Service
	db  *store.Store
}

func newLane(db *store.Store, at time.Time) *tryLane {
	clk := &handClock{now: at}
	return &tryLane{clk: clk, db: db, svc: task.New(db, clk, task.Config{KeepWindow: 24 * time.Hour, TimeLimit: 4 * time.Hour, Answerable: map[domain.EventSource]bool{"github": true}})}
}

func (l *tryLane) wait(d time.Duration) { l.clk.now = l.clk.now.Add(d) }

// tryCase is one pull request address the Try runs on: its number, and the commit its head is at.
type tryCase struct {
	number int
	commit string
}

func (c tryCase) url() string { return fmt.Sprintf("https://github.com/%s/pull/%d", tryOwn, c.number) }

// armStart is how an arm's first task starts: the person's Try starts it, on the case's pull request, with the home repository
// and a client repository beside its own.
func (l *tryLane) armStart(ctx context.Context, c tryCase, r tryRun) (*player, error) {
	id, err := l.db.NextTaskID(ctx)
	if err != nil {
		return nil, fmt.Errorf("task number: %w", err)
	}
	in := task.EventInput{
		ID: id, Repo: mustRepo(tryOwn), Spec: domain.Spec{Name: "Regression check", File: domain.SavedSpecDir + "regression-check.yaml"},
		Event:  domain.Event{Source: "github", Group: domain.EventGroup(fmt.Sprintf("%s#%d", tryOwn, c.number)), Rev: domain.Revision(c.commit), Context: []byte(pullContext(c.number, "Cover the filter", c.commit))},
		Prompt: "Run the Regression check saved task.", By: "Mia", SpecVersion: r.spec.N, Ref: fmt.Sprintf("refs/pull/%d/head", c.number), Commit: domain.Commit(c.commit),
		Forge: []domain.ForgeGrant{
			{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgeComment, domain.ForgePush, domain.ForgePullRequest}},
			{Repo: mustRepo(tryHome), Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}},
			{Repo: mustRepo(tryBilling), Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}},
		},
		HomeCommit: tryHomeCommit, Heads: map[domain.Repo]domain.Commit{mustRepo(tryHome): r.home, mustRepo(tryBilling): r.billing}, ArmRun: id,
	}
	return l.begin(ctx, in)
}

// startedTask is a task that its starter started in the arm, as task_start does: the same arm run, home commit and pins,
// and an event whose context names the starter.
func (l *tryLane) startedTask(ctx context.Context, from *player, saved domain.SpecName, file string) (*player, error) {
	id, err := l.db.NextTaskID(ctx)
	if err != nil {
		return nil, fmt.Errorf("task number: %w", err)
	}
	parent, err := l.db.Load(ctx, from.id)
	if err != nil {
		return nil, fmt.Errorf("load task %s: %w", from.id, err)
	}
	// The starter notes the start on itself as task_start does, which its page lists the started task from.
	note := domain.NoteText(domain.PhaseTaskStarted, fmt.Sprintf("#%s %s", id, saved))
	if _, err = l.svc.RecordNote(ctx, from.id, note); err != nil {
		return nil, wrap("note the start", err)
	}
	start := domain.TaskStartContext{Parent: from.id, Saved: saved}
	raw, err := json.Marshal(start)
	if err != nil {
		return nil, wrap("encode the start", err)
	}
	heads := parent.Pins()
	own := parent.Repo
	commit := heads[own]
	delete(heads, own)
	in := task.EventInput{
		ID: id, Repo: own, Spec: domain.Spec{Name: saved, File: file}, SpecVersion: 1,
		Event:  domain.Event{Source: domain.TaskSource, Group: start.Group(), Rev: domain.Revision("task-" + string(id)), Context: raw},
		Prompt: "Run the " + string(saved) + " saved task.", ArmRun: parent.ArmRun, HomeCommit: parent.HomeCommit, Commit: commit, Heads: heads,
		Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}, {Repo: mustRepo(tryHome), Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}}},
	}
	return l.begin(ctx, in)
}

func (l *tryLane) begin(ctx context.Context, in task.EventInput) (*player, error) {
	if _, err := l.svc.StartByEvent(ctx, in); err != nil {
		return nil, wrap("start "+string(in.ID), err)
	}
	p := &player{svc: l.svc, store: l.db, id: in.ID, repo: in.Repo, resultURL: resultBase() + string(in.ID), runner: "build-1", at: l.clk.Now}
	for _, st := range setUp() {
		l.wait(time.Duration(st.wait) * 3 * time.Second)
		if err := st.do(ctx, p); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// setUpTime is how long a task takes from its machine taking it to its agent running, as setUp plays it.
const setUpTime = 21 * time.Second

// runFor lets the task work until it has run for d since a machine took it, then publishes its result line.
func (l *tryLane) runFor(ctx context.Context, p *player, d time.Duration, line string, steps int, tokens int64) error {
	l.wait(d - setUpTime)
	return l.finish(ctx, p, line, steps, tokens)
}

func (l *tryLane) finish(ctx context.Context, p *player, line string, steps int, tokens int64) error {
	if err := publish(0, line).do(ctx, p); err != nil {
		return err
	}
	return wrap("usage", l.db.KeepUsage(ctx, p.id, domain.Usage{Steps: steps, Tokens: tokens, Model: tryModel}))
}

// waitFor takes the task to waiting for the tasks it started, after it ran for d since a machine took it.
func (l *tryLane) waitFor(ctx context.Context, p *player, d time.Duration) error {
	l.wait(d - setUpTime)
	_, err := l.svc.WaitForStarted(ctx, p.id)
	return wrap("wait for started", err)
}

// wake takes the waiting task back to running a few seconds after the tasks it started ended.
func (l *tryLane) wake(ctx context.Context, p *player) error {
	l.wait(5 * time.Second)
	_, err := l.svc.Report(ctx, p.id, task.Report{Kind: task.StartsEnded, Run: 1})
	return wrap("starts ended", err)
}

func mustRepo(text string) domain.Repo {
	r, err := domain.ParseRepo(text)
	if err != nil {
		panic(err) // a constant of this file
	}
	return r
}

// tryRun is what the arms of the seeded Try share: the store, the saved task version they run, the commits of the other
// repositories they read, and when they start.
type tryRun struct {
	db            *store.Store
	spec          domain.SettingsVersion
	home, billing domain.Commit
	at            time.Time
}

// seedTry seeds one Try of the Regression check whose arms made things, for the Try page and the task page to draw
// every state they have: a candidate whose first task started a task that started another, with a branch, a pull
// request, moved home commits, kept proposals and a copy note; a baseline that failed with a refused request and made
// nothing; and a case on which both arms made one commit. It adds nothing when the Try is there.
func seedTry(ctx context.Context, db *store.Store, now time.Time) error {
	if _, err := db.TryByKey(ctx, "Mia", tryKey); !errors.Is(err, domain.ErrNotFound) {
		return wrap("seeded Try", err)
	}
	spec, err := db.LatestTaskSpec(ctx, domain.SavedSpecDir+"regression-check.yaml")
	if err != nil {
		return wrap("the Regression check saved task", err)
	}
	r := tryRun{db: db, spec: spec, home: "a7c3e19d5f02", billing: "5d20b8f4c9e1", at: now.Add(-3 * time.Hour)}
	cases := []tryCase{{129, "9f3b1c07a2d4"}, {131, "c41d88e0b6a5"}}
	candA, err := r.candidate(ctx, cases[0])
	if err != nil {
		return err
	}
	baseA, err := r.baseline(ctx, cases[0])
	if err != nil {
		return err
	}
	r.at = r.at.Add(20 * time.Minute)
	candB, baseB, err := r.secondCase(ctx, cases[1])
	if err != nil {
		return err
	}
	start := domain.TryStart{Spec: "Regression check", Change: domain.HomeRefs{Ref: "wave10-seed", BaseRef: "wave10-seed-base"}, N: 1, Key: tryKey}
	var tasks []domain.TryTask
	for i, id := range []domain.TaskID{candA, baseA, candB, baseB} {
		c := cases[i/2]
		tasks = append(tasks, domain.TryTask{Task: id, Arm: domain.TryArms[i%2], Case: c.url()})
		if i%2 == 0 {
			start.Cases = append(start.Cases, c.url())
		}
	}
	_, err = db.AddTry(ctx, domain.HomeTry{TryStart: start, By: "Mia", Tasks: tasks})
	return wrap("keep the Try", err)
}

// candidate plays the candidate arm of the first case: three tasks in a chain, each starting the next and waiting
// for it, which made a branch and a pull request of the repository, moved the home repository's main, pushed a branch of
// a client repository, kept two proposals and noted the copy it opened. It gives the id of the first task.
func (r tryRun) candidate(ctx context.Context, c tryCase) (domain.TaskID, error) {
	l := newLane(r.db, r.at)
	a, b, last, err := r.startChain(ctx, l, c)
	if err != nil {
		return "", err
	}
	if err := endChain(ctx, l, a, b, last); err != nil {
		return "", err
	}
	if err := r.candidateCopies(ctx, a.id, l.clk.now, c); err != nil {
		return "", err
	}
	return a.id, r.proposals(ctx, b.id, last.id)
}

// startChain starts the first task, which starts the second, which starts the last, each waiting for the one it started.
func (r tryRun) startChain(ctx context.Context, l *tryLane, c tryCase) (a, b, last *player, err error) {
	if a, err = l.armStart(ctx, c, r); err != nil {
		return nil, nil, nil, err
	}
	copied := domain.CopyOpened{Took: 41 * time.Second, Bytes: 212_000_000}
	if _, err = l.svc.RecordNote(ctx, a.id, copied.Note(a.repo)); err != nil {
		return nil, nil, nil, wrap("copy note", err)
	}
	if err = l.waitFor(ctx, a, 180*time.Second); err != nil {
		return nil, nil, nil, err
	}
	if b, err = l.startedTask(ctx, a, "Project map", domain.SavedSpecDir+"project-map.yaml"); err != nil {
		return nil, nil, nil, err
	}
	if err = l.waitFor(ctx, b, 140*time.Second); err != nil {
		return nil, nil, nil, err
	}
	last, err = l.startedTask(ctx, b, "Regression check", domain.SavedSpecDir+"regression-check.yaml")
	return a, b, last, err
}

// endChain ends the last task, then wakes each task that waited for the one it started and ends it. The first task runs
// 9.8 minutes by the arm's count: its tasks' time less what they waited.
func endChain(ctx context.Context, l *tryLane, a, b, last *player) error {
	if err := l.runFor(ctx, last, 120*time.Second, "Pass: 3 of 3 expected results", 23, 27_000); err != nil {
		return err
	}
	if err := l.wake(ctx, b); err != nil {
		return err
	}
	l.wait(68 * time.Second)
	if err := l.finish(ctx, b, "Project map refreshed with the cover filter case.", 31, 44_000); err != nil {
		return err
	}
	if err := l.wake(ctx, a); err != nil {
		return err
	}
	l.wait(80 * time.Second)
	return l.finish(ctx, a, "Pass: the cover filter shows on both pull requests", 58, 70_000)
}

func pushed(name, sha string, subjects ...string) domain.ShadowBranch {
	return domain.ShadowBranch{Name: name, SHA: sha, Subjects: subjects}
}

// seedCopy saves the copy of a repository an arm run holds: the refs it was seeded with, and what the arm made.
func (r tryRun) seedCopy(ctx context.Context, arm domain.TaskID, repo string, newest int, made domain.ShadowMade) error {
	seed := &domain.CopySeed{Refs: map[string]domain.Commit{"refs/heads/main": "0c9e4a7d1b33"}, Newest: newest}
	_, err := r.db.SaveCopy(ctx, arm, mustRepo(repo), 0, domain.CopySaved{Seeded: seed, Made: made})
	return wrap("copy of "+repo, err)
}

func (r tryRun) candidateCopies(ctx context.Context, arm domain.TaskID, at time.Time, c tryCase) error {
	pull := domain.ShadowPull{
		Number: 130, Title: "Cover the new filter", Head: "cover-filter", Base: "main", SHA: "2be7f90c41aa", Created: at.Add(-4 * time.Minute),
		Body:     "Adds a cover filter flag to the case list and tests it.",
		Diff:     "diff --git a/cases/filter.go b/cases/filter.go\n--- a/cases/filter.go\n+++ b/cases/filter.go\n@@ -1,3 +1,4 @@\n+var coverFilter = flag.Bool(\"cover-filter\", false, \"list only the cases a change covers\")\n",
		Comments: []domain.ShadowNote{{ID: 1, Body: "The filter reads the case map, so run Project map first.", At: at.Add(-3 * time.Minute)}},
	}
	for _, m := range []struct {
		repo   string
		newest int
		made   domain.ShadowMade
	}{
		{tryOwn, c.number, domain.ShadowMade{
			Branches: []domain.ShadowBranch{pushed("cover-filter", "2be7f90c41aa", "Add a cover filter flag", "Test the cover filter")},
			Pulls:    []domain.ShadowPull{pull},
		}},
		{tryHome, 12, domain.ShadowMade{Branches: []domain.ShadowBranch{pushed("main", string(r.home), "Add the filter case to the case map", "Refresh the project map", "Fix a stale case path")}}},
		{tryBilling, 40, domain.ShadowMade{Branches: []domain.ShadowBranch{pushed("bump-sdk", string(r.billing), "Bump the payments SDK", "Update the lockfile")}}},
	} {
		if err := r.seedCopy(ctx, arm, m.repo, m.newest, m.made); err != nil {
			return err
		}
	}
	return nil
}

// proposals keeps the two proposals of the candidate: a change of two files of the home repository by the Project map
// task, and an edit of the saved task by the last Regression check.
func (r tryRun) proposals(ctx context.Context, mapTask, checkTask domain.TaskID) error {
	files := domain.KeptProposal{Task: mapTask, Key: "p1", Text: "Add the cover filter case to the project map.", Files: []domain.ProposedFile{
		{Path: "cases/cover-filter.md", Text: "# Cover filter\n\nOpen the list with the cover filter flag and check that only the covered cases show.\n"},
		{Path: "map/index.md", Text: "# Project map\n\n- cases/cover-filter.md\n"},
	}}
	edit := domain.KeptProposal{Task: checkTask, Key: "p2", Text: "Ask for a screenshot of each new filter state.", Spec: &domain.SpecChange{
		File: domain.SavedSpecDir + "regression-check.yaml", Base: r.spec.N,
		Text: strings.Replace(r.spec.Text, "Never merge or approve.", "Take a screenshot of each new filter state.\n\nNever merge or approve.", 1),
	}}
	for _, p := range []domain.KeptProposal{files, edit} {
		if _, _, err := r.db.KeepProposal(ctx, p); err != nil {
			return wrap("keep proposal", err)
		}
	}
	return nil
}

// baseline plays the baseline arm of the first case: one task that failed after a refused request, and made nothing.
func (r tryRun) baseline(ctx context.Context, c tryCase) (domain.TaskID, error) {
	l := newLane(r.db, r.at)
	p, err := l.armStart(ctx, c, r)
	if err != nil {
		return "", err
	}
	hit := domain.BlockedHit{
		Task: p.id, Proxy: domain.BoxProxy, Host: "fonts.example.com", Port: 443, Method: "GET", Path: "/css2", Reason: domain.DenyHost,
		Entry: domain.Suggest("GET", "/css2", domain.Repo{}), At: l.clk.now.Add(90 * time.Second),
	}
	if err := r.db.RecordBlocked(ctx, hit); err != nil {
		return "", wrap("blocked request", err)
	}
	if err := r.seedCopy(ctx, p.id, tryOwn, c.number, domain.ShadowMade{}); err != nil {
		return "", err
	}
	return p.id, l.runFor(ctx, p, 672*time.Second, "Fail: the case map names a case path that does not exist", 64, 78_000)
}

// secondCase plays both arms of the second case: one task each, which passed and pushed one commit.
func (r tryRun) secondCase(ctx context.Context, c tryCase) (cand, base domain.TaskID, err error) {
	for _, arm := range []struct {
		span   time.Duration
		steps  int
		tokens int64
		out    *domain.TaskID
	}{{246 * time.Second, 41, 52_000, &cand}, {276 * time.Second, 44, 55_000, &base}} {
		l := newLane(r.db, r.at)
		p, err := l.armStart(ctx, c, r)
		if err != nil {
			return "", "", err
		}
		made := domain.ShadowMade{Branches: []domain.ShadowBranch{pushed("late-banner-copy", "7d41e0a9b2c6", "Show the late banner on the marks page")}}
		if err := r.seedCopy(ctx, p.id, tryOwn, c.number, made); err != nil {
			return "", "", err
		}
		if err := l.runFor(ctx, p, arm.span, "Pass: 3 of 3 expected results", arm.steps, arm.tokens); err != nil {
			return "", "", err
		}
		*arm.out = p.id
	}
	return cand, base, nil
}
