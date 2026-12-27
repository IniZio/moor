package main

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// bindThread keeps id as the task of the Slack thread ref.
func bindThread(t *testing.T, a *app, id domain.TaskID, ref string) {
	t.Helper()
	_, db := a.tasks()
	k := domain.ThreadKey{Surface: "slack", Ref: ref}
	if _, err := db.OpenThread(context.Background(), k, domain.Thread{StartedBy: "Mia", Line: &domain.MessageData{}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.StartThread(context.Background(), k, id); err != nil {
		t.Fatal(err)
	}
}

// applyLink has the agent of id propose linking repo and Mia apply it on the run page.
func applyLinkOf(t *testing.T, a *app, id domain.TaskID, repo domain.Repo) {
	t.Helper()
	if text, isErr := a.propose(string(id), map[string]any{"why": "Link " + repo.Name(), "repository": string(repo.Path)}); isErr {
		t.Fatalf("propose %s: %q", repo.Path, text)
	}
	list, err := a.store().Asks(context.Background(), id)
	i := slices.IndexFunc(list, func(x domain.Ask) bool { return x.Open() && x.Spec != nil && x.Spec.Repo == repo })
	if err != nil || i < 0 {
		t.Fatalf("asks %+v %v, want the open link of %s", list, err, repo)
	}
	a.answerSpec(string(id), list[i], "Apply").has(t, http.StatusOK)
}

// A thread of a channel no repository names, refused forge_clone of shop-web, links it: its proxy's forge_clone of
// shop-web then checks it out with the read prompts start with and no push. ui-kit, whose settings give prompts none,
// is linked with no grant and forge_clone of it stays refused.
func TestForgeCloneOfALinkedRepositoryPassesWithThePromptsAccessAlone(t *testing.T) {
	t.Parallel()
	p := threadCloneRig(t)
	id := threadNoChannel(t, p.app)
	bindThread(t, p.app, id, "T0/"+quietChan+"/5.0")
	_, db := p.tasks()
	eventually(t, "the task running", stateIs(t, db, id, domain.Running))
	if _, isErr := p.cloneTool(id, map[string]any{"repo": "example-org/shop-web"}); !isErr {
		t.Fatal("forge_clone of shop-web passed before the link")
	}
	applyLinkOf(t, p.app, id, shopWeb)
	want := "github.com/example-org/shop-web is checked out at /workspace/shop-web at commit " + fakeHead[:12] + "; read its AGENTS.md there if it has one.\n"
	if text, isErr := p.cloneTool(id, map[string]any{"repo": "example-org/shop-web"}); isErr || text != want {
		t.Errorf("forge_clone shop-web after the link: error %v, %q, want %q", isErr, text, want)
	}
	policy := p.boxPolicy(newTokens(p.key), id)
	if got := grantOn(policy, shopWeb); !slices.Equal(got, []string{"read"}) {
		t.Errorf("the proxy's grant on shop-web %v, want read and no push", got)
	}
	applyLinkOf(t, p.app, id, uiKit)
	tk, err := db.Load(context.Background(), id)
	if err != nil || len(tk.Grant(uiKit)) != 0 || len(tk.Grant(shopWeb)) == 0 {
		t.Errorf("grants %+v %v, want shop-web held and nothing on ui-kit", tk.Repos, err)
	}
	refusal := domain.ForgeRefusal(uiKit, tk.SpecRef(), "forge_clone", uiKit.String(), false)
	if text, isErr := p.cloneTool(id, map[string]any{"repo": "example-org/ui-kit"}); !isErr || text != refusal {
		t.Errorf("forge_clone ui-kit: error %v, %q, want %q", isErr, text, refusal)
	}
}
