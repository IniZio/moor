package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// cloneRig is a replica with one machine whose runner runs on a fake host, on a forge that serves shop-web and
// docs-site.
func cloneRig(t *testing.T) (*replica, *machineRig) {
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
	return p, m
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

func TestARepositoryGrantedMidRunIsClonedBesideTheAgentAndRecordedForEveryLaterStart(t *testing.T) {
	p, m := cloneRig(t)
	svc, db := p.tasks()
	ctx := context.Background()
	id, err := db.NextTaskID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StartByPerson(ctx, task.StartInput{ID: id, Repo: shopWeb, Prompt: "Look around", By: "Mia",
		Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}}}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the task running", stateIs(t, db, id, domain.Running))
	text, isErr := p.cloneTool(id, map[string]any{"repo": "example-org/docs-site"})
	if !isErr || !strings.HasPrefix(text, "moor refused forge_clone github.com/example-org/docs-site\n") {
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
	if line := p.storedAsk(string(id), ask.ID).AnswerLine(); !strings.HasSuffix(line, "Adds read on example-org/docs-site. Call forge_clone for example-org/docs-site to check it out at /workspace/docs-site.") {
		t.Errorf("the agent is typed %q, want the next step to call forge_clone", line)
	}
	text, isErr = p.cloneTool(id, map[string]any{"repo": "example-org/docs-site"})
	if want := "github.com/example-org/docs-site is checked out at /workspace/docs-site at commit " + fakeHead[:12] + "; read its AGENTS.md there if it has one.\n"; isErr || text != want {
		t.Fatalf("the clone answered error %v, %q, want %q", isErr, text, want)
	}
	got, err := db.Load(ctx, id)
	if err != nil || !got.Lock.TreeOf(docsSite) || got.Lock.CommitOf(docsSite) != fakeHead {
		t.Fatalf("the start record holds %+v (%v), want docs-site's tree at %s", got.Lock, err, fakeHead)
	}
	if p := got.Prefetched(); len(p) != 2 || p[1] != docsSite {
		t.Errorf("a later start of the task brings in %v, want docs-site after shop-web", p)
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
