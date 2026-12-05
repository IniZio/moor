package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// cloneRig is a replica with one machine whose runner runs on a fake host, on a forge that serves shop-web and
// docs-site.
func cloneRig(t *testing.T) (*replica, *machineRig, *githubtest.Fake) {
	t.Helper()
	fake := githubtest.NewForTest(t)
	fake.AddInstallation("example-org", false, "example-org/shop-web", "example-org/docs-site")
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	git := "rules:\n  github-git:\n    hosts: [github.com]\n    credential: github\n    inject: {basic_user: x-access-token}\n    allow: [\"GET|POST /{repo}.git/**\"]\n"
	p.do(put("Mia", 0, appDoc(fake.URL(), key)+git)).has(t, http.StatusOK)
	m := enrol(t, p, "host-a")
	m.run(t, p.addr)
	eventually(t, "the machine linked", func() bool { return p.machines("Mia")[m.id].State == "linked" })
	return p, m, fake
}

// fakeHead is the commit each checkout of the fake host gives.
const fakeHead = "5f0e2b19c4d7a1b2c3d4e5f60718293a4b5c6d7e"

// checkoutsOf counts the checkouts asked for into dir.
func (h *fakeHost) checkoutsOf(dir string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, d := range h.checkedOut {
		if d == dir {
			n++
		}
	}
	return n
}

func (p *replica) cloneTool(id domain.TaskID, args map[string]any) (string, bool) {
	p.t.Helper()
	return toolText(p.t, p.do(toolCallWith(string(id), p.taskToken(string(id)), "forge_clone", args)))
}

func repositoryCommits(t *testing.T, p *replica, id domain.TaskID) map[string]string {
	t.Helper()
	var d struct {
		Task struct {
			Repositories []struct{ Repository, Commit string }
		}
	}
	got := p.do(get("Mia", "/api/tasks/"+string(id)))
	if err := json.Unmarshal([]byte(got.body), &d); err != nil {
		t.Fatalf("task %s: %v %s", id, err, got.body)
	}
	out := map[string]string{}
	for _, r := range d.Task.Repositories {
		out[r.Repository] = r.Commit
	}
	return out
}

// grantDocs starts a prompt task on shop-web that may read it, has its agent propose reading docs-site and a person
// apply it, and gives the task and the line typed to the agent.
func grantDocs(t *testing.T, p *replica) (domain.TaskID, string) {
	t.Helper()
	svc, db := p.tasks()
	ctx := context.Background()
	id, err := db.NextTaskID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	in := task.StartInput{ID: id, Repo: shopWeb, Prompt: "Look around", By: "Mia", Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}}}
	if _, err := svc.StartByPerson(ctx, in); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the task running", stateIs(t, db, id, domain.Running))
	if text, isErr := p.cloneTool(id, map[string]any{"repo": "example-org/docs-site"}); !isErr || !strings.HasPrefix(text, "moor refused forge_clone github.com/example-org/docs-site\n") {
		t.Fatalf("a clone before the grant answered error %v, %q, want the four lines", isErr, text)
	}
	v1, err := db.LatestTaskSpec(ctx, domain.OwnSpecFile(id))
	if err != nil {
		t.Fatal(err)
	}
	if _, isErr := p.propose(string(id), map[string]any{"why": "Read the docs", "task_spec": withDocs(t, v1.Text)}); isErr {
		t.Fatal("the proposal was refused")
	}
	ask := p.taskSpecAsks(string(id))[0]
	p.answerAsk(string(id), ask.ID, "Apply").has(t, http.StatusOK)
	return id, p.storedAsk(string(id), ask.ID).AnswerLine()
}

func TestARepositoryGrantedMidRunIsClonedBesideTheAgentAndRecordedForEveryLaterStart(t *testing.T) {
	t.Parallel()
	p, m, _ := cloneRig(t)
	id, line := grantDocs(t, p)
	if !strings.HasSuffix(line, "Adds read on example-org/docs-site. Call forge_clone for example-org/docs-site to check it out at /workspace/docs-site.") {
		t.Errorf("the agent is typed %q, want the next step to call forge_clone", line)
	}
	text, isErr := p.cloneTool(id, map[string]any{"repo": "example-org/docs-site"})
	if want := "github.com/example-org/docs-site is checked out at /workspace/docs-site at commit " + fakeHead[:12] + "; read its AGENTS.md there if it has one.\n"; isErr || text != want {
		t.Fatalf("the clone answered error %v, %q, want %q", isErr, text, want)
	}
	_, db := p.tasks()
	got, err := db.Load(context.Background(), id)
	if err != nil || !got.Lock.TreeOf(docsSite) || got.Lock.CommitOf(docsSite) != fakeHead || !slices.Equal(got.Prefetched(), []domain.Repo{shopWeb, docsSite}) {
		t.Fatalf("the start record holds %+v (%v), want docs-site's tree at %s brought in by every later start", got.Lock, err, fakeHead)
	}
	if c := repositoryCommits(t, p, id)[docsSite.String()]; c != fakeHead {
		t.Errorf("the run page lists docs-site at %q, want %s", c, fakeHead)
	}
	if _, isErr := p.cloneTool(id, map[string]any{"repo": "docs-site", "ref": "main"}); !isErr {
		t.Error("a clone at another ref than the recorded commit was taken")
	}
	if n := m.host.checkoutsOf("docs-site"); n != 1 {
		t.Errorf("docs-site was checked out %d times, want once", n)
	}
}

func TestAReadGrantedOnAPublicRunRepositoryWhoseTreeCameAtTheStartNamesNoClone(t *testing.T) {
	t.Parallel()
	p, _, _ := cloneRig(t)
	id, text := startOn(t, p, domain.ForgeGrant{Repo: docsSite, Actions: []domain.ForgeAction{domain.ForgeRead}})
	_, db := p.tasks()
	if got, err := db.Load(context.Background(), id); err != nil || !got.Lock.TreeOf(shopWeb) {
		t.Fatalf("the start record holds %+v (%v), want shop-web's tree, which the forge serves with no token", got.Lock, err)
	}
	docs := "    \"github.com/example-org/docs-site\": [read]\n"
	if !strings.Contains(text, docs) {
		t.Fatalf("no read of docs-site in %q", text)
	}
	if _, isErr := p.propose(string(id), map[string]any{"why": "Push later", "task_spec": strings.Replace(text, docs, docs+"    \".\": [read]\n", 1)}); isErr {
		t.Fatal("the proposal was refused")
	}
	ask := p.taskSpecAsks(string(id))[0]
	p.answerAsk(string(id), ask.ID, "Apply").has(t, http.StatusOK)
	if line := p.storedAsk(string(id), ask.ID).AnswerLine(); !strings.HasSuffix(line, "Adds read on example-org/shop-web.") {
		t.Errorf("the agent is typed %q, want no forge_clone for shop-web, whose tree came at the start", line)
	}
}

func TestAReadGrantedOnARunRepositoryTheStartCheckedNothingOutOfNamesTheClone(t *testing.T) {
	t.Parallel()
	p, m, _ := cloneRig(t)
	m.host.failCheckout = "fatal: unable to access the repository: The requested URL returned error: 403"
	id, text := startOn(t, p)
	_, db := p.tasks()
	if got, err := db.Load(context.Background(), id); err != nil || got.Lock.CommitOf(shopWeb) != "" {
		t.Fatalf("the start record holds %+v (%v), want no commit of shop-web, whose checkout at the start failed", got.Lock, err)
	}
	if _, isErr := p.propose(string(id), map[string]any{"why": "Read the code", "task_spec": strings.Replace(text, "on:\n  workflow_dispatch:\n", "on:\n  workflow_dispatch:\npermissions:\n  forge:\n    \".\": [read]\n", 1)}); isErr {
		t.Fatal("the proposal was refused")
	}
	ask := p.taskSpecAsks(string(id))[0]
	p.answerAsk(string(id), ask.ID, "Apply").has(t, http.StatusOK)
	if line := p.storedAsk(string(id), ask.ID).AnswerLine(); !strings.HasSuffix(line, "Adds read on example-org/shop-web. Call forge_clone for example-org/shop-web to check it out at /workspace/shop-web.") {
		t.Errorf("the agent is typed %q, want the next step to call forge_clone for shop-web, nothing of which is checked out", line)
	}
}

// startOn starts a prompt task on shop-web with grants and runs it, and gives it and its own spec's first version.
func startOn(t *testing.T, p *replica, grants ...domain.ForgeGrant) (domain.TaskID, string) {
	t.Helper()
	svc, db := p.tasks()
	ctx := context.Background()
	id, err := db.NextTaskID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StartByPerson(ctx, task.StartInput{ID: id, Repo: shopWeb, Prompt: "Look around", By: "Mia", Forge: grants}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the task running", stateIs(t, db, id, domain.Running))
	v1, err := db.LatestTaskSpec(ctx, domain.OwnSpecFile(id))
	if err != nil {
		t.Fatal(err)
	}
	return id, v1.Text
}
