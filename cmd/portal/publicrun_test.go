package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// startFree starts a free prompt with an empty forge list, so no grant, on repo as Mia.
func (a *app) startFree(repo string) domain.TaskID {
	a.t.Helper()
	b, _ := json.Marshal(map[string]any{"repository": repo, "prompt": "Read the code", "forge": []string{}})
	r := a.do(req{method: http.MethodPost, path: "/api/tasks", person: "Mia", json: true, body: string(b)})
	r.has(a.t, http.StatusCreated)
	var out struct {
		Task struct{ ID string } `json:"task"`
	}
	if err := json.Unmarshal([]byte(r.body), &out); err != nil {
		a.t.Fatal(err)
	}
	return domain.TaskID(out.Task.ID)
}

func blockedOf(t *testing.T, p *replica, id domain.TaskID) int {
	t.Helper()
	var snap blockedSnap
	got := p.do(get("Mia", "/api/tasks/"+string(id)))
	if err := json.Unmarshal([]byte(got.body), &snap); err != nil {
		t.Fatalf("snapshot %v: %s", err, got.body)
	}
	return len(snap.Blocked)
}

func TestARunRepositoryWithNoGrantIsPrefetchedWhenPublicAndLeftWithNoTreeNoteOrRefusalWhenPrivate(t *testing.T) {
	t.Parallel()
	fake := githubtest.NewForTest(t)
	fake.AddInstallation("example-org", false, "example-org/shop-web", "example-org/billing")
	fake.SetPrivate("example-org/billing")
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	git := "rules:\n  github-git:\n    hosts: [github.com]\n    credential: github\n    inject: {basic_user: x-access-token}\n    allow: [\"GET|POST /{repo}.git/**\"]\n"
	p.setApp(key)
	p.do(put("Mia", 0, appDoc(fake.URL())+git)).has(t, http.StatusOK)
	_, db := p.tasks()
	for _, name := range []string{"host-a", "host-b"} {
		m := enrol(t, p, name)
		m.run(t, p.addr)
		eventually(t, name+" linked", func() bool { return p.machines("Mia")[m.id].State == "linked" })
	}
	p.do(get("Mia", "/tasks")).has(t, http.StatusOK)

	public := p.startFree("example-org/shop-web")
	eventually(t, "the public task running", stateIs(t, db, public, domain.Running))
	if got, _ := db.Load(context.Background(), public); !got.Lock.TreeOf(shopWeb) {
		t.Fatalf("the public run repository has no tree in %+v", got.Lock.Repos)
	}
	checked := domain.NoteText(domain.PhaseCheckout, "shop-web: main at 5f0e2b19c4d7")
	eventually(t, "the public run repository checked out", func() bool { return len(notesOf(t, p, public, checked)) == 1 })

	private := p.startFree("example-org/billing")
	eventually(t, "the private task running", stateIs(t, db, private, domain.Running))
	billing := domain.Repo{Host: "github.com", Path: "example-org/billing"}
	if got, _ := db.Load(context.Background(), private); got.Lock.TreeOf(billing) {
		t.Fatalf("the private run repository with no grant has a tree in %+v", got.Lock.Repos)
	}
	if got := notesOf(t, p, private, domain.PhaseCheckout); len(got) != 0 {
		t.Fatalf("the private run repository has checkout notes %q, want none", got)
	}
	if n := blockedOf(t, p, private); n != 0 {
		t.Fatalf("the task lists %d refusals before its agent asked for anything, want none", n)
	}
	report := `{"task":"` + string(private) + `","host":"github.com","port":443,"method":"GET","path":"/example-org/billing.git/info/refs","rule":"github-git","reason":"forge_not_granted"}`
	p.do(asProxy(http.MethodPost, "/internal/blocked", newTokens(p.key).mint(private, domain.BoxProxy), report)).has(t, http.StatusNoContent)
	if n := blockedOf(t, p, private); n != 1 {
		t.Fatalf("after the agent's own clone the task lists %d refusals, want it", n)
	}
}
