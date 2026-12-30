package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// handClock is the time a scene sets, so each row of a seeded task carries the time a real run would have given it.
type handClock struct{ now time.Time }

func (c *handClock) Now() time.Time { return c.now }

// scene is one seeded task: who starts it, where, when, and the steps it goes through after its set up.
type scene struct {
	by, repo, prompt string
	spec, source     string
	version          int
	draft            bool
	// boxes is how many Boxes the spec's task holds, 0 for a spec that does not say.
	boxes int
	// group, context and commit make a pull request event of a spec's task: the pull request's group, its payload, and its head.
	group, context, commit string
	ago                    time.Duration
	// applied starts the scene's task as the Prepare that an Apply in the thread of the task seeded just before queued.
	applied bool
	setUp   bool
	then    []func(context.Context, *staged) error
}

// staged is a scene being played: the player that writes its rows and the clock they read.
type staged struct {
	*player
	clk   *handClock
	db    *store.Store
	blobs domain.BlobStore
}

func (s *staged) wait(d time.Duration) { s.clk.now = s.clk.now.Add(d) }

// scenes give every Run page state the mock draws, each with its parts, outputs and blocked requests.
var scenes = []scene{
	{by: "Eli", repo: "example-org/docs-site", prompt: "Refresh the install guide screenshots", ago: 3 * 24 * time.Hour, setUp: true, then: steps(published("Four screenshots replaced."), published("Seven screenshots replaced."))},
	{spec: "PR evidence", source: "github", repo: "example-org/shop-web", ago: 50 * time.Minute, setUp: true, then: steps(cancelled)},
	{by: "Fay", repo: "example-org/shop-web", prompt: "Upgrade the date library and check the order pages still render", ago: 40 * time.Minute, then: steps(failedIn("setup", "desk container exited with code 137 (out of memory)"))},
	{by: "Ken", repo: "example-org/infra-config", prompt: "Where does the staging ingress get its TLS certificate?", ago: 5 * time.Hour, setUp: true, then: steps(published("cert-manager issues it from Let's Encrypt through the letsencrypt-prod ClusterIssuer."), boxMoved(domain.MainBox, domain.BoxAsleep))},
	{by: "Dana", repo: "example-org/shop-web", prompt: "Add a wishlist button to the product page and keep it after sign-in", ago: 30 * time.Minute, setUp: true, then: steps(blocked, produced, published("Added the wishlist button and checked it in the browser."))},
	{by: "Ken", repo: "example-org/shop-api", prompt: "Write tests for the refund flow and fix what fails", ago: 9 * time.Minute, setUp: true, then: steps(limited)},
	{spec: "Dependency check", source: "run", draft: true, by: "Mia", repo: "example-org/shop-api", ago: 2 * time.Minute, setUp: true},
	{by: "Eli", repo: "example-org/docs-site", prompt: "Replace the outdated screenshots in the install guide", ago: time.Minute},
	{spec: "PR evidence", source: "github", repo: "example-org/shop-web", ago: 20 * time.Minute, setUp: true, then: steps(blocked, published("Five of five flows passed."), commented)},
	{spec: "Regression check", source: "github", boxes: 2, repo: "example-org/school-web", ago: 30 * time.Second},
	{by: "Mia", repo: "example-org/shop-web", prompt: "Preview the checkout redesign next to the old page", ago: 14 * time.Minute, setUp: true, then: steps(boxMoved(domain.MainBox, domain.BoxReady), boxMoved("preview", domain.BoxReady), boxMoved("db", domain.BoxAsleep))},
}

// resultBase is where a scene's result page is, https://results.example/ unless DEVSEED_RESULT_BASE says another
// address, such as a local server of a page to look at.
func resultBase() string {
	if b := os.Getenv("DEVSEED_RESULT_BASE"); b != "" {
		return b
	}
	return "https://results.example/"
}

// olderScenes are n tasks older than the scenes, one every few minutes in pairs that share a time, as tasks an event
// started together do, so the Tasks list has more than a page to scroll.
func olderScenes(n int) []scene {
	var out []scene
	for i := range max(n, 0) {
		sc := scene{by: []string{"Mia", "Ken", "Dana", "Eli"}[i%4], repo: "example-org/shop-web", ago: 4*24*time.Hour + time.Duration(i/2)*7*time.Minute}
		release := n - 2*(i/2) - 1 + i%2
		sc.prompt = fmt.Sprintf("Update the changelog for release 1.%d", release)
		if i%3 != 0 {
			sc.setUp, sc.then = true, steps(published(fmt.Sprintf("Changelog for 1.%d is ready.", release)))
		}
		out = append(out, sc)
	}
	return out
}

// boxMoved is a Box of the task, named name, coming to state: its first row starts it, as a task with a second Box does.
func boxMoved(name domain.BoxName, state domain.BoxState) func(context.Context, *staged) error {
	return func(ctx context.Context, s *staged) error {
		s.wait(20 * time.Second)
		_, err := s.svc.Report(ctx, s.id, task.Report{Kind: task.BoxMoved, Run: 1, Box: state, BoxName: name})
		return wrap("box moved", err)
	}
}

func steps(fs ...func(context.Context, *staged) error) []func(context.Context, *staged) error {
	return fs
}

func seedScenes(ctx context.Context, db *store.Store, blobs domain.BlobStore, now time.Time, list []scene) error {
	for _, sc := range list {
		id, err := db.NextTaskID(ctx)
		if err != nil {
			return fmt.Errorf("task number: %w", err)
		}
		if err := sc.play(ctx, db, blobs, id, now); err != nil {
			return fmt.Errorf("scene %s: %w", id, err)
		}
	}
	return nil
}

// play starts the scene's task at its time, sets it up when the scene says, then takes its further steps.
func (sc scene) play(ctx context.Context, db *store.Store, blobs domain.BlobStore, id domain.TaskID, now time.Time) error {
	clk := &handClock{now: now.Add(-sc.ago)}
	svc := task.New(db, clk, task.Config{KeepWindow: 24 * time.Hour, TimeLimit: 4 * time.Hour, Answerable: map[domain.EventSource]bool{"github": true}, Blobs: blobs})
	repo, err := domain.ParseRepo(sc.repo)
	if err != nil {
		return fmt.Errorf("scene repository: %w", err)
	}
	s := &staged{player: &player{svc: svc, store: db, id: id, repo: repo, resultURL: resultBase() + string(id), runner: "build-1", at: clk.Now}, clk: clk, db: db, blobs: blobs}
	if err := sc.start(ctx, s); err != nil {
		return err
	}
	var steps []func(context.Context, *staged) error
	if sc.setUp {
		for _, st := range setUp() {
			steps = append(steps, func(ctx context.Context, s *staged) error {
				s.wait(time.Duration(st.wait) * 3 * time.Second)
				return st.do(ctx, s.player)
			})
		}
	}
	for _, step := range append(steps, sc.then...) {
		if err := step(ctx, s); err != nil {
			return err
		}
	}
	return nil
}

func (sc scene) start(ctx context.Context, s *staged) error {
	if sc.applied {
		return wrap("start", sc.prepare(ctx, s))
	}
	if sc.spec == "" {
		_, err := s.svc.StartByPerson(ctx, task.StartInput{ID: s.id, Repo: s.repo, Prompt: sc.prompt, By: domain.Person(sc.by)})
		return wrap("start", err)
	}
	src := domain.EventSource(sc.source)
	in := task.EventInput{
		ID: s.id, Repo: s.repo, Spec: domain.Spec{Name: domain.SpecName(sc.spec), File: "tasks/" + slug(sc.spec) + ".yaml"},
		Event:  domain.Event{Source: src, Group: domain.EventGroup(cmp.Or(sc.group, "seed-"+string(s.id))), Rev: domain.Revision(cmp.Or(sc.commit, "rev-"+string(s.id)))},
		Prompt: "Run the " + sc.spec + " spec.", By: domain.Person(sc.by), SpecVersion: sc.version, Commit: domain.Commit(sc.commit), Boxes: sc.boxes,
	}
	if sc.context != "" {
		in.Event.Context = json.RawMessage(sc.context)
	}
	if sc.draft {
		in.DraftOf = in.Spec.Name
	}
	_, err := s.svc.StartByEvent(ctx, in)
	return wrap("start", err)
}

func (sc scene) prepare(ctx context.Context, s *staged) error {
	n, err := strconv.Atoi(string(s.id))
	if err != nil {
		return fmt.Errorf("task number %s: %w", s.id, err)
	}
	mark := domain.Prepare{Machine: s.runner, Key: "seed-" + string(s.id), Setup: "make setup", Asked: domain.TaskID(strconv.Itoa(n - 1)), Apply: 1}
	_, err = s.svc.StartPrepare(ctx, domain.PrepareStart{ID: s.id, Repo: s.repo, Commit: "5f0e2b1c4d", By: domain.Person(sc.by), Prompt: sc.prompt, Mark: mark})
	return err //nolint:wrapcheck // start wraps it
}

func slug(name string) string { return strings.ReplaceAll(strings.ToLower(name), " ", "-") }

func published(line string) func(context.Context, *staged) error {
	return func(ctx context.Context, s *staged) error {
		s.wait(4 * time.Minute)
		return publish(0, line).do(ctx, s.player)
	}
}

// commented is the answer a pull request's task owes, posted once its result is up.
func commented(ctx context.Context, s *staged) error {
	s.wait(10 * time.Second)
	return delivered(0).do(ctx, s.player)
}

func cancelled(ctx context.Context, s *staged) error {
	s.wait(9 * time.Second)
	_, err := s.svc.Cancel(ctx, s.id)
	return wrap("cancel", err)
}

func failedIn(phase, reason string) func(context.Context, *staged) error {
	return func(ctx context.Context, s *staged) error {
		if err := slotTaken(ctx, s.player); err != nil {
			return err
		}
		s.wait(12 * time.Second)
		if err := note(domain.PhaseDesk, "build-1")(ctx, s.player); err != nil {
			return err
		}
		s.wait(2 * time.Minute)
		_, err := s.svc.Report(ctx, s.id, task.Report{Kind: task.PartFailed, Run: 1, Text: phase + " failed: " + reason})
		return wrap("part failed", err)
	}
}

func produced(ctx context.Context, s *staged) error {
	s.wait(3 * time.Minute)
	base := "https://github.com/" + string(s.repo.Path)
	for _, d := range []domain.OutputData{
		{Kind: domain.OutputBranchPush, URL: base + "/tree/wishlist-button", Title: "wishlist-button"},
		{Kind: domain.OutputPullRequest, URL: base + "/pull/57", Title: "Add a wishlist button", Draft: true},
		{Kind: domain.OutputComment, URL: base + "/pull/57#issuecomment-1", Title: "Screenshots of the button"},
	} {
		if _, err := s.svc.RecordOutput(ctx, s.id, d); err != nil {
			return wrap("output", err)
		}
	}
	return nil
}

func blocked(ctx context.Context, s *staged) error {
	for _, h := range []domain.BlockedHit{
		{Proxy: domain.BoxProxy, Host: "fonts.example.com", Port: 443, Method: "GET", Path: "/css2", Reason: domain.DenyHost, Entry: domain.Suggest("GET", "/css2", domain.Repo{})},
		{Proxy: domain.BoxProxy, Host: "registry.example.org", Port: 443, Method: "GET", Path: "/left-pad", Reason: domain.DenyHost, Entry: domain.Suggest("GET", "/left-pad", domain.Repo{})},
		{Proxy: domain.BoxProxy, Host: "settings.sdk.monitor.azure.com", Port: 443, Method: "GET", Path: "/v2/settings", Reason: domain.DenyHost, Entry: domain.Suggest("GET", "/v2/settings", domain.Repo{})},
		{Proxy: domain.BoxProxy, Host: "eastus2-3.in.applicationinsights.azure.com", Port: 443, Method: "POST", Path: "/v2.1/track", Reason: domain.DenyHost, Entry: domain.Suggest("POST", "/v2.1/track", domain.Repo{})},
	} {
		h.Task, h.At = s.id, s.clk.now
		if err := s.db.RecordBlocked(ctx, h); err != nil {
			return wrap("blocked request", err)
		}
	}
	// The same host a minute later, so its line gives a first and a last time.
	s.wait(time.Minute)
	again := domain.BlockedHit{Proxy: domain.BoxProxy, Host: "settings.sdk.monitor.azure.com", Port: 443, Method: "GET", Path: "/v2/settings/more", Reason: domain.DenyHost, Entry: domain.Suggest("GET", "/v2/settings/more", domain.Repo{}), Task: s.id, At: s.clk.now}
	return wrap("blocked request", s.db.RecordBlocked(ctx, again))
}

func limited(ctx context.Context, s *staged) error {
	s.wait(6 * time.Minute)
	_, err := s.svc.ModelLimit(ctx, s.db, s.id, task.Limit{Host: "api.anthropic.com", Until: s.clk.now.Add(29 * time.Minute)})
	return wrap("model limit", err)
}
