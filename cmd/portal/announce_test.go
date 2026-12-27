package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/answer"
	"github.com/IniZio/moor/internal/domain"
)

// fakeSlack is Slack's chat.postMessage, recording each request it takes and answering reply.
type fakeSlack struct {
	srv   *httptest.Server
	mu    sync.Mutex
	posts []slackPost
	reply string
}

type slackPost struct {
	Path, Auth string
	Body       struct {
		Channel string `json:"channel"`
		Text    string `json:"text"`
		Blocks  []struct {
			Type string `json:"type"`
			Text struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"text"`
			Rows [][]struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"rows"`
		} `json:"blocks"`
	}
}

func newFakeSlack(t *testing.T) *fakeSlack {
	t.Helper()
	f := &fakeSlack{reply: `{"ok":true,"ts":"1.2"}`}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := slackPost{Path: r.URL.Path, Auth: r.Header.Get("Authorization")}
		if err := json.NewDecoder(r.Body).Decode(&p.Body); err != nil {
			t.Errorf("slack got a body that is not JSON: %v", err)
		}
		f.mu.Lock()
		f.posts = append(f.posts, p)
		reply := f.reply
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSlack) got() []slackPost {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.posts)
}

// table is the cells of a post's table block, header row first, nil when it has none.
func (p slackPost) table() [][]string {
	for _, b := range p.Body.Blocks {
		if b.Type != "table" {
			continue
		}
		var out [][]string
		for _, row := range b.Rows {
			var cells []string
			for _, c := range row {
				cells = append(cells, c.Text)
			}
			out = append(out, cells)
		}
		return out
	}
	return nil
}

func (p slackPost) section() string {
	for _, b := range p.Body.Blocks {
		if b.Type == "section" {
			return b.Text.Text
		}
	}
	return ""
}

// sweepReads is the store's side of an announcement: the tasks of the saved task and their result versions.
type sweepReads struct {
	tasks    []domain.Task
	versions map[domain.TaskID][]domain.ResultVersion
}

func (r *sweepReads) Versions(_ context.Context, id domain.TaskID) ([]domain.ResultVersion, error) {
	return r.versions[id], nil
}

func (r *sweepReads) ListTasks(_ context.Context, f domain.TaskFilter) (domain.TaskList, error) {
	var out domain.TaskList
	for _, t := range r.tasks {
		if t.Spec != nil && t.Spec.Name == f.Spec {
			out.Items = append(out.Items, domain.TaskListing{Task: t, Page: len(r.versions[t.ID])})
		}
	}
	slices.SortFunc(out.Items, func(a, b domain.TaskListing) int { return b.Task.CreatedAt.Compare(a.Task.CreatedAt) })
	out.Total = len(out.Items)
	return out, nil
}

var (
	hkfc  = domain.Repo{Host: "github.com", Path: "oursky/hkfc"}
	sweep = domain.TaskSpec{
		Name: "cve-sweep", Notify: []domain.NotifySink{domain.NotifySlack},
		Results: domain.ResultWords{{Word: "Fix", Outcome: domain.OutcomeFail}, {Word: "Check", Outcome: domain.OutcomeLook}, {Word: "Fine", Outcome: domain.OutcomePass}},
	}
)

const reportHead = "| Case | Where | Do | Result |\n|---|---|---|---|\n"

const (
	viteRow = "| vite: CVE-2026-140097 | vite 5.0.2, dev server | bump vite to 5.4.12 | Fix |\n"
	nextRow = "| next: CVE-2026-29927 | next 14.1, middleware | bump next to 14.2.25 | Fix |\n"
	zlibRow = "| zlib: CVE-2026-0001 | zlib in the base image | rebuild the image | Fine |\n"
)

// sweepTask is a run of the sweep on hkfc, day days after the first, ended in state.
func sweepTask(id string, day int, state domain.State) domain.Task {
	return domain.Task{
		ID: domain.TaskID(id), Repo: hkfc, State: state, StartedBy: "event:schedule",
		Spec:      &domain.Spec{Name: sweep.Name, File: "cve-sweep.yaml"},
		Event:     &domain.Event{Source: "portal", Group: "cve-sweep.yaml@github.com/oursky/hkfc", Rev: "2026-12-20T09:30 Asia/Hong_Kong"},
		CreatedAt: time.Date(2026, 12, 17+day, 1, 30, 0, 0, time.UTC),
	}
}

func resultVersion(id domain.TaskID, n int, report string) domain.ResultVersion {
	return domain.ResultVersion{Task: id, N: n, Line: "act", Summary: report}
}

type announceSetup struct {
	slack   *fakeSlack
	reads   *sweepReads
	channel string
	token   string
}

func newAnnounceSetup(t *testing.T) *announceSetup {
	return &announceSetup{slack: newFakeSlack(t), reads: &sweepReads{versions: map[domain.TaskID][]domain.ResultVersion{}}, channel: "C0HKFC", token: "xoxb-test"}
}

func (s *announceSetup) run(t *domain.Task, versions ...string) {
	s.reads.tasks = append(s.reads.tasks, *t)
	for i, v := range versions {
		s.reads.versions[t.ID] = append(s.reads.versions[t.ID], resultVersion(t.ID, i+1, v))
	}
}

func (s *announceSetup) announcer() *answer.Announcer {
	return answer.NewAnnouncer(answer.AnnounceDeps{
		Reads:   s.reads,
		Spec:    func(context.Context, domain.Task) (domain.TaskSpec, error) { return sweep, nil },
		Channel: func(context.Context, domain.SettingsRepo) (string, error) { return s.channel, nil },
		Post: &slack.Client{API: s.slack.srv.URL + "/", HTTP: s.slack.srv.Client(), Token: func(context.Context) (string, error) {
			if s.token == "" {
				return "", domain.ErrNotFound
			}
			return s.token, nil
		}},
		PublicURL: "https://moor.example",
	})
}

func (s *announceSetup) ended(t *testing.T, task domain.Task) error {
	t.Helper()
	if err := s.announcer().Ended(context.Background(), task); err != nil {
		return fmt.Errorf("ended: %w", err)
	}
	return nil
}

func TestANewFixRowPostsOneMessageWithItsTable(t *testing.T) {
	t.Parallel()
	s := newAnnounceSetup(t)
	task := sweepTask("41", 1, domain.Done)
	s.run(&task, reportHead+viteRow+zlibRow)
	if err := s.ended(t, task); err != nil {
		t.Fatal(err)
	}
	posts := s.slack.got()
	if len(posts) != 1 {
		t.Fatalf("slack got %d posts, want 1", len(posts))
	}
	p := posts[0]
	if p.Path != "/chat.postMessage" || p.Auth != "Bearer xoxb-test" || p.Body.Channel != "C0HKFC" {
		t.Errorf("post went to %s as %q in %q, want /chat.postMessage as the bot in C0HKFC", p.Path, p.Auth, p.Body.Channel)
	}
	line := "*hkfc* · cve-sweep · 1 to fix · <https://moor.example/tasks/41|Open in moor>"
	if p.section() != line || p.Body.Text != line {
		t.Errorf("section %q and text %q, want both %q", p.section(), p.Body.Text, line)
	}
	want := [][]string{{"Case", "Where", "Do", "Result"}, {"vite: CVE-2026-140097", "vite 5.0.2, dev server", "bump vite to 5.4.12", "Fix"}}
	if got := p.table(); !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("table %q, want %q", got, want)
	}
}

func TestTheSameCaseOnTheNextRunPostsNothing(t *testing.T) {
	t.Parallel()
	s := newAnnounceSetup(t)
	before, task := sweepTask("40", 0, domain.Done), sweepTask("41", 1, domain.Done)
	s.run(&before, reportHead+viteRow)
	s.run(&task, reportHead+viteRow)
	if err := s.ended(t, task); err != nil {
		t.Fatal(err)
	}
	if posts := s.slack.got(); len(posts) != 0 {
		t.Errorf("slack got %d posts of a case the run before told, want none", len(posts))
	}
}

func TestANewCaseOnTheNextRunPostsOnlyThatRow(t *testing.T) {
	t.Parallel()
	s := newAnnounceSetup(t)
	before, task := sweepTask("40", 0, domain.Done), sweepTask("41", 1, domain.Done)
	s.run(&before, reportHead+viteRow)
	s.run(&task, reportHead+viteRow+nextRow)
	if err := s.ended(t, task); err != nil {
		t.Fatal(err)
	}
	posts := s.slack.got()
	if len(posts) != 1 {
		t.Fatalf("slack got %d posts, want 1", len(posts))
	}
	rows := posts[0].table()
	if len(rows) != 2 || rows[1][0] != "next: CVE-2026-29927" {
		t.Errorf("table %q, want the header and the next row alone", rows)
	}
	if !strings.Contains(posts[0].section(), "· 1 to fix ·") {
		t.Errorf("section %q, want it to count the one new row", posts[0].section())
	}
}

func TestARunWithNoFixOrCheckRowPostsNothing(t *testing.T) {
	t.Parallel()
	s := newAnnounceSetup(t)
	task := sweepTask("41", 1, domain.Done)
	s.run(&task, "14 advisories checked, 0 rows.\n\n"+reportHead+zlibRow)
	if err := s.ended(t, task); err != nil {
		t.Fatal(err)
	}
	if posts := s.slack.got(); len(posts) != 0 {
		t.Errorf("slack got %d posts of a run with nothing to act on, want none", len(posts))
	}
}

func TestARepositoryWithNoChannelPostsNothing(t *testing.T) {
	t.Parallel()
	s := newAnnounceSetup(t)
	s.channel = ""
	task := sweepTask("41", 1, domain.Done)
	s.run(&task, reportHead+viteRow)
	if err := s.ended(t, task); err != nil {
		t.Fatal(err)
	}
	if posts := s.slack.got(); len(posts) != 0 {
		t.Errorf("slack got %d posts for a repository with no channel, want none", len(posts))
	}
}

func TestASecondVersionOfTheSameTaskDoesNotPostItsRowsAgain(t *testing.T) {
	t.Parallel()
	s := newAnnounceSetup(t)
	task := sweepTask("41", 1, domain.Done)
	s.run(&task, reportHead+viteRow, reportHead+viteRow+nextRow)
	if err := s.ended(t, task); err != nil {
		t.Fatal(err)
	}
	posts := s.slack.got()
	if len(posts) != 1 {
		t.Fatalf("slack got %d posts of a task that published twice, want 1", len(posts))
	}
	if rows := posts[0].table(); len(rows) != 3 || rows[1][0] != "vite: CVE-2026-140097" || rows[2][0] != "next: CVE-2026-29927" {
		t.Errorf("table %q, want each row of the standing version once", rows)
	}
}

func TestAFailedRunPostsOneLine(t *testing.T) {
	t.Parallel()
	s := newAnnounceSetup(t)
	task := sweepTask("41", 1, domain.Failed)
	task.Failure = "the model connection was lost\n\nstream reset after 3 tries"
	s.run(&task)
	if err := s.ended(t, task); err != nil {
		t.Fatal(err)
	}
	posts := s.slack.got()
	if len(posts) != 1 {
		t.Fatalf("slack got %d posts of a failed run, want 1", len(posts))
	}
	line := "*hkfc* · cve-sweep failed: the model connection was lost · <https://moor.example/tasks/41|Open in moor>"
	if posts[0].Body.Text != line || posts[0].section() != line || posts[0].table() != nil {
		t.Errorf("text %q, section %q, table %q; want the one line %q and no table", posts[0].Body.Text, posts[0].section(), posts[0].table(), line)
	}
}

func TestSlackRefusingThePostSurfacesItsError(t *testing.T) {
	t.Parallel()
	s := newAnnounceSetup(t)
	s.slack.reply = `{"ok":false,"error":"channel_not_found"}`
	task := sweepTask("41", 1, domain.Done)
	s.run(&task, reportHead+viteRow)
	if err := s.ended(t, task); err == nil || !strings.Contains(err.Error(), "channel_not_found") {
		t.Errorf("err = %v, want Slack's channel_not_found", err)
	}
}

func TestAMissingSlackSecretSurfacesItsName(t *testing.T) {
	t.Parallel()
	s := newAnnounceSetup(t)
	s.token = ""
	task := sweepTask("41", 1, domain.Done)
	s.run(&task, reportHead+viteRow)
	if err := s.ended(t, task); err == nil || !strings.Contains(err.Error(), "slack") {
		t.Errorf("err = %v, want it to name the slack secret", err)
	}
	if posts := s.slack.got(); len(posts) != 0 {
		t.Errorf("slack got %d posts with no token, want none", len(posts))
	}
}
