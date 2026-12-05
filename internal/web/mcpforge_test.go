package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

var (
	appRepo   = domain.Repo{Host: "github.com", Path: "oursky/app"}
	docsRepo  = domain.Repo{Host: "github.com", Path: "oursky/docs"}
	libRepo   = domain.Repo{Host: "github.com", Path: "oursky/lib"}
	apiRepo   = domain.Repo{Host: "github.com", Path: "oursky/api"}
	vaultRepo = domain.Repo{Host: "github.com", Path: "oursky/vault"}
)

const docsCommit = "d0c5d0c5d0c5d0c5d0c5d0c5d0c5d0c5d0c5d0c5"

// forgeTask is task 7 of the spec pr-evidence on app: it reads app and docs, pushes and opens pull requests on api,
// comments on lib and may do nothing on vault. Each action but none reads.
func forgeTask() domain.Task {
	return domain.Task{
		ID: "7", State: domain.Running, Repo: appRepo, Spec: &domain.Spec{Name: "pr-evidence"},
		Repos: []domain.TaskRepo{
			{Repo: appRepo, Actions: []domain.ForgeAction{domain.ForgeRead}},
			{Repo: docsRepo, Actions: []domain.ForgeAction{domain.ForgeRead}},
			{Repo: apiRepo, Actions: []domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest}},
			{Repo: libRepo, Actions: []domain.ForgeAction{domain.ForgeComment}},
			{Repo: vaultRepo},
		},
	}
}

type cloneAsked struct {
	id   domain.TaskID
	repo domain.Repo
	ref  string
}

// fakeForge answers each clone with the next of errs, then with the repository's directory at docsCommit. during runs
// while a clone is in flight.
type fakeForge struct {
	mu     sync.Mutex
	asked  []cloneAsked
	errs   []error
	during func()
}

func (f *fakeForge) ForgeClone(_ context.Context, id domain.TaskID, repo domain.Repo, ref string) (wire.ForgeCloneReply, error) {
	f.mu.Lock()
	f.asked = append(f.asked, cloneAsked{id, repo, ref})
	var err error
	if len(f.errs) > 0 {
		err, f.errs = f.errs[0], f.errs[1:]
	}
	during := f.during
	f.mu.Unlock()
	if during != nil {
		during()
	}
	return wire.ForgeCloneReply{Dir: repo.Name(), Commit: docsCommit}, err
}

func (f *fakeForge) calls() []cloneAsked {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]cloneAsked(nil), f.asked...)
}

func forgePortal(t *testing.T, f Forge, task domain.Task, holder string) *httptest.Server {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret", BoxProgress: 20 * time.Millisecond}, Deps{
		Forge: f, TaskTokens: taskTokens{"7": "task.seven", "8": "task.eight"}, Blocked: noBlocked{},
		Terms: holderTerms{holder: holder}, Tasks: oneTask{t: task},
	})
	if err != nil {
		t.Fatal(err)
	}
	return timedServer(t, h)
}

func cloneOf(t *testing.T, srv *httptest.Server, args map[string]any) (string, bool) {
	t.Helper()
	return callTool(t, srv, "forge_clone", args)
}

func TestForgeCloneOfAGrantedRepositoryAsksTheRunnerAndSaysWhereTheTreeIs(t *testing.T) {
	f := &fakeForge{}
	srv := forgePortal(t, f, forgeTask(), "")
	cases := []struct {
		name string
		args map[string]any
		want cloneAsked
	}{
		{"a read by owner/name", map[string]any{"repo": "oursky/docs"}, cloneAsked{"7", docsRepo, ""}},
		{"a read by its directory name, at a ref", map[string]any{"repo": "docs", "ref": "release/1.2"}, cloneAsked{"7", docsRepo, "release/1.2"}},
		{"push and pull_request, which read", map[string]any{"repo": "github.com/oursky/api"}, cloneAsked{"7", apiRepo, ""}},
		{"the task's own repository as .", map[string]any{"repo": "."}, cloneAsked{"7", appRepo, ""}},
		{"comment, which reads", map[string]any{"repo": "lib"}, cloneAsked{"7", libRepo, ""}},
	}
	for _, c := range cases {
		text, isErr := cloneOf(t, srv, c.args)
		calls := f.calls()
		want := fmt.Sprintf("%s is checked out at /workspace/%s at commit d0c5d0c5d0c5; read its AGENTS.md there if it has one.\n", c.want.repo, c.want.repo.Name())
		if isErr || text != want || calls[len(calls)-1] != c.want {
			t.Errorf("%s: error %v, text %q, asked %+v, want %q after asking %+v", c.name, isErr, text, calls[len(calls)-1], want, c.want)
		}
	}
}

func TestForgeCloneOfARepositoryWithNoReadGetsTheFourLinesAndNeverReachesTheRunner(t *testing.T) {
	free := forgeTask()
	free.Spec = nil
	other := domain.Repo{Host: "github.com", Path: "oursky/other"}
	cases := []struct {
		name  string
		task  domain.Task
		repo  string
		lines string
	}{
		{"a repository the spec lists with no action", forgeTask(), "vault", domain.ForgeRefusal(vaultRepo, "pr-evidence", "forge_clone", vaultRepo.String())},
		{"a repository the task never named", forgeTask(), "oursky/other", domain.ForgeRefusal(other, "pr-evidence", "forge_clone", other.String())},
		{"a repository off a free prompt's own spec", free, "oursky/other", domain.ForgeRefusal(other, free.SpecRef(), "forge_clone", other.String())},
	}
	for _, c := range cases {
		f := &fakeForge{}
		text, isErr := cloneOf(t, forgePortal(t, f, c.task, ""), map[string]any{"repo": c.repo})
		if !isErr || text != c.lines || strings.Count(text, "\n") != 4 || len(f.calls()) != 0 {
			t.Errorf("%s: error %v, text %q, runner asked %d times, want the four lines %q", c.name, isErr, text, len(f.calls()), c.lines)
		}
	}
}

func TestForgeCloneRefusesARefOrRepositoryThatReachesElsewhereBeforeAskingAnyone(t *testing.T) {
	f := &fakeForge{}
	srv := forgePortal(t, f, forgeTask(), "")
	cases := map[string]map[string]any{
		"a ref that is an option":       {"repo": "docs", "ref": "--upload-pack=/tmp/x"},
		"a ref that is an expression":   {"repo": "docs", "ref": "main:secret"},
		"a ref reaching up the history": {"repo": "docs", "ref": "main~3"},
		"a repository that is a path":   {"repo": "../vault"},
		"a repository that is a URL":    {"repo": "https://example.org/x/y.git"},
		"no repository":                 {"repo": ""},
	}
	for name, args := range cases {
		text, isErr := cloneOf(t, srv, args)
		if !isErr || !strings.HasPrefix(text, "forge_clone: ") || strings.Count(text, "\n") != 1 {
			t.Errorf("%s: error %v, text %q, want one line saying what is wrong", name, isErr, text)
		}
	}
	if calls := f.calls(); len(calls) != 0 {
		t.Fatalf("the runner was asked %+v, want none", calls)
	}
}

func TestForgeCloneAtAnotherRefThanTheRecordedCommitSaysSo(t *testing.T) {
	refused := fmt.Errorf("forge clone: %w: oursky/docs is recorded at d0c5d0c5d0c5 for this task, so every start of it reads that commit: call forge_clone without ref", domain.ErrRefused)
	text, isErr := cloneOf(t, forgePortal(t, &fakeForge{errs: []error{refused}}, forgeTask(), ""), map[string]any{"repo": "docs", "ref": "main"})
	if want := "oursky/docs is recorded at d0c5d0c5d0c5 for this task, so every start of it reads that commit: call forge_clone without ref\n"; !isErr || text != want {
		t.Errorf("error %v, text %q, want %q", isErr, text, want)
	}
}

func TestForgeCloneOnAnOldRunnerOrBehindAnOldReplicaAnswersOnePlainSentence(t *testing.T) {
	const older = "this task's runner is a release older and cannot check out a repository for it, so clone github.com/oursky/docs with git through the proxy: git clone https://github.com/oursky/docs.git /workspace/docs\n"
	old := &fakeForge{errs: []error{fmt.Errorf("forge clone of 7: %w: %w", domain.ErrOldRunner, domain.ErrRefused)}}
	if text, isErr := cloneOf(t, forgePortal(t, old, forgeTask(), ""), map[string]any{"repo": "docs"}); !isErr || text != older {
		t.Errorf("an old runner: error %v, text %q, want %q", isErr, text, older)
	}
	replica := httptest.NewServer(http.NotFoundHandler())
	defer replica.Close()
	near := &fakeForge{}
	text, isErr := cloneOf(t, forgePortal(t, near, forgeTask(), replica.URL), map[string]any{"repo": "docs"})
	if want := "the portal is being updated and the replica that holds this task's link cannot clone yet. Call forge_clone again in a minute.\n"; !isErr || text != want || len(near.calls()) != 0 {
		t.Errorf("a replica before the route: error %v, text %q, this replica asked %d times, want %q", isErr, text, len(near.calls()), want)
	}
}

func TestForgeCloneAcrossAHopIsAskedWhereTheTasksLinkIsAndNowhereElse(t *testing.T) {
	far := &fakeForge{}
	holder := forgePortal(t, far, forgeTask(), "")
	near := &fakeForge{}
	_, isErr := cloneOf(t, forgePortal(t, near, forgeTask(), holder.URL), map[string]any{"repo": "docs", "ref": "main"})
	if calls := far.calls(); isErr || len(calls) != 1 || calls[0] != (cloneAsked{"7", docsRepo, "main"}) || len(near.calls()) != 0 {
		t.Errorf("error %v; the holder was asked %+v, this replica %+v", isErr, calls, near.calls())
	}
}

func TestForgeCloneSendsProgressWhileTheCheckoutRuns(t *testing.T) {
	f := &fakeForge{during: func() { time.Sleep(120 * time.Millisecond) }}
	srv := forgePortal(t, f, forgeTask(), "")
	var mu sync.Mutex
	var notes []string
	cs, err := desk(t, srv, "task.seven", func(p *mcp.ProgressNotificationParams) {
		mu.Lock()
		notes = append(notes, p.Message)
		mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	params := &mcp.CallToolParams{Name: "forge_clone", Arguments: map[string]any{"repo": "docs"}}
	params.SetProgressToken("p1")
	if _, isErr := textOf(t, cs, params); isErr {
		t.Fatal("the clone failed")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(notes) == 0 || !strings.HasPrefix(notes[0], "checking out github.com/oursky/docs, ") {
		t.Errorf("progress %q, want notes naming the checkout", notes)
	}
}

func TestForgeCloneIsATaskToolOnlyWhereTheDeploymentHasForge(t *testing.T) {
	cs, err := desk(t, forgePortal(t, &fakeForge{}, forgeTask(), ""), "task.seven", nil)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	if !slices.Equal(names, []string{"forge_clone", "refused"}) {
		t.Errorf("a task's tools are %v, want forge_clone beside refused", names)
	}
}

func TestForgeClonesReplicaRouteTakesOnlyTheReplicasSecret(t *testing.T) {
	for name, token := range map[string]string{"no token": "", "another task's token": "task.eight"} {
		r, _ := http.NewRequest(http.MethodPost, forgePortal(t, &fakeForge{}, forgeTask(), "").URL+"/internal/forge/7/clone", strings.NewReader("{}"))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: the replica route answered %d, want 401", name, resp.StatusCode)
		}
	}
}
