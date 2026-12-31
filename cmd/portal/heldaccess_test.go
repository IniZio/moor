package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// heldRig is kai's held Box api on a rig whose settings let a Box read GitHub, with the token of its proxy.
type heldRig struct {
	*hookRig
	b     domain.Box
	box   string
	store *store.Store
}

func newHeldRig(t *testing.T) heldRig {
	t.Helper()
	r := newHookRig(t, defaultHome())
	r.setSecrets(map[string]string{"staging/value": stagingValue})
	cur := r.current()
	r.do(put("Mia", cur.Version, cur.Text+buildRules)).has(t, http.StatusOK)
	b, db := r.holding()
	return heldRig{hookRig: r, b: b, box: newTokens(r.key).mint(b.Key, domain.BoxProxy), store: db}
}

// working is a running task kai started in Box in that reads shop-web.
func working(id string, state domain.State, in domain.TaskID) domain.Task {
	t := seeded(id, 1, state, "kai")
	t.Repos = []domain.TaskRepo{{Repo: t.Repo, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	t.InBox = in
	return t
}

func (h heldRig) policyOf(t *testing.T, key domain.TaskID, token string) wire.Policy {
	t.Helper()
	got := h.do(asProxy(http.MethodGet, "/internal/policy/"+string(key), token, ""))
	got.has(t, http.StatusOK)
	var p wire.Policy
	if err := json.Unmarshal([]byte(got.body), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func reachesGitHub(p wire.Policy) bool {
	return slices.ContainsFunc(p.Rules, func(r wire.PolicyRule) bool { return r.Credential == "github" })
}

func (h heldRig) github(key domain.TaskID, token string) reply {
	return h.do(asProxy(http.MethodPost, "/internal/credentials/value", token, `{"task":"`+string(key)+`","credential":"github"}`))
}

func (h heldRig) report(t *testing.T, detail, pull string) {
	t.Helper()
	blocked := `{"task":"` + string(h.b.Key) + `","host":"github.com","port":443,"method":"POST","path":"/example-org/shop-web.git/git-receive-pack","rule":"github-git","reason":"push_not_allowed","detail":"` + detail + `"}`
	h.do(asProxy(http.MethodPost, "/internal/blocked", h.box, blocked)).has(t, http.StatusNoContent)
	h.do(asProxy(http.MethodPost, "/internal/tasks/"+string(h.b.Key)+"/outputs", h.box, `{"kind":"pull_request","url":"`+pull+`","title":"Fix the links"}`)).has(t, http.StatusNoContent)
}

func TestAHeldBoxsProxyServesTheTaskWorkingInItUntilThatTaskEnds(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.seed(working("41", domain.Running, h.b.Key))
	ctx, db := context.Background(), h.store
	step := 1 << 20
	expect := func(when string, spec int, github bool) {
		t.Helper()
		p := h.policyOf(t, h.b.Key, h.box)
		if p.SpecVersion != spec || reachesGitHub(p) != github {
			t.Errorf("%s: spec version %d and GitHub %v, want %d and %v", when, p.SpecVersion, reachesGitHub(p), spec, github)
		}
		got := h.github(h.b.Key, h.box)
		if github != (got.code == http.StatusOK) {
			t.Errorf("%s: the GitHub value: %d %s", when, got.code, got.body)
		}
		if !github {
			got.lacks(t, "fake-token")
		}
	}
	expect("free", 0, false)
	if err := db.ClaimBox(ctx, h.b.Key, "41", time.Now()); err != nil {
		t.Fatal(err)
	}
	expect("taken", step, true)
	if repos, _ := h.lastToken(t); !slices.Equal(repos, []string{"shop-web"}) {
		t.Errorf("the token is for %v, want the task's repository alone", repos)
	}
	h.report(t, "pushing tags is not allowed from a task", pr12)
	task := h.do(get("kai", "/api/tasks/41"))
	task.has(t, http.StatusOK, "pushing tags is not allowed from a task", pr12)
	h.sql("UPDATE tasks SET state = 'done' WHERE id = '41'")
	expect("its task ended", 2*step-1, false)
	if err := db.FreeBox(ctx, h.b.Key, "41", time.Now()); err != nil {
		t.Fatal(err)
	}
	expect("given back", 2*step, false)
	h.report(t, "pushing a branch nobody started", pr13)
	after := h.do(get("kai", "/api/tasks/41"))
	after.lacks(t, "pushing a branch nobody started", pr13)
}

// keptAfter tells whether a proxy holding have keeps p: neither of p's versions falls below have's.
func keptAfter(p, have wire.Policy) bool {
	return p.Version >= have.Version && p.SpecVersion >= have.SpecVersion
}

// The Box's own version is below its task's, and the next task's, of another repository, below the one before. A proxy
// keeps each policy served over the one before, and none from before a hand-over after it.
func TestAHeldBoxsProxyKeepsEachPolicyAsTasksOfOtherRepositoriesTakeIt(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	ctx, db := context.Background(), h.store
	other := domain.Repo{Host: "github.com", Path: "example-org/other"}
	for i, w := range []domain.RepoSpecWrite{{Repo: shopWeb}, {Repo: shopWeb, Base: 1}, {Repo: other}} {
		w.Text, w.By, w.At = "hosts: [b"+strconv.Itoa(i)+".example.com]\n", "Mia", time.Now()
		if _, err := db.SaveRepoSpec(ctx, w); err != nil {
			t.Fatal(i, err)
		}
	}
	next := working("45", domain.Running, h.b.Key)
	next.Repo, next.Repos = other, []domain.TaskRepo{{Repo: other, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	h.seed(working("41", domain.Running, h.b.Key), next)
	served := []wire.Policy{h.policyOf(t, h.b.Key, h.box)}
	hands := []int{}
	step := func(name string, handOver bool) {
		t.Helper()
		p := h.policyOf(t, h.b.Key, h.box)
		if have := served[len(served)-1]; !keptAfter(p, have) {
			t.Errorf("%s: versions %d and %d fall below %d and %d, so the proxy keeps the one before", name, p.Version, p.SpecVersion, have.Version, have.SpecVersion)
		}
		if handOver {
			hands = append(hands, len(served))
		}
		served = append(served, p)
	}
	h.handOver(h.b.Key, "", "41")
	step("taken", true)
	cur := h.current()
	h.do(put("Mia", cur.Version, cur.Text+"\n")).has(t, http.StatusOK)
	step("settings saved", false)
	h.sql("UPDATE tasks SET state = 'done' WHERE id = '41'")
	step("its task ended", true)
	h.handOver(h.b.Key, "41", "45")
	step("taken by a task of another repository", true)
	for _, i := range hands {
		if keptAfter(served[i-1], served[i]) {
			t.Errorf("a policy from before hand-over %d is kept after it", i)
		}
	}
}

// handOver gives key back from task from, when from is set, and has task to take it.
func (h heldRig) handOver(key, from, to domain.TaskID) {
	h.t.Helper()
	ctx := context.Background()
	if from != "" {
		if err := h.store.FreeBox(ctx, key, from, time.Now()); err != nil {
			h.t.Fatal(err)
		}
	}
	if err := h.store.ClaimBox(ctx, key, to, time.Now()); err != nil {
		h.t.Fatal(err)
	}
}

func TestAHeldBoxsProxyServesNoTaskOfAnotherBoxOrOneThatEnded(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	ctx, db := context.Background(), h.store
	now := time.Now()
	other, err := db.MakeBox(ctx, domain.Box{Owner: "kai", Name: "web", Host: "build-1", State: domain.HeldBoxRunning, CreatedAt: now, ChangedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	h.seed(working("42", domain.Running, h.b.Key), working("43", domain.Done, other.Key), working("44", domain.Running, other.Key))
	h.handOver(other.Key, "", "42")
	otherBox := newTokens(h.key).mint(other.Key, domain.BoxProxy)
	if p := h.policyOf(t, other.Key, otherBox); reachesGitHub(p) {
		t.Errorf("a Box whose row names another Box's task is served that task's policy")
	}
	if got := h.github(other.Key, otherBox); got.code != http.StatusNotFound {
		t.Errorf("a Box whose row names another Box's task got its value: %d %s", got.code, got.body)
	}
	if got := h.github(other.Key, h.box); got.code != http.StatusUnauthorized {
		t.Errorf("one Box's token on another Box: %d %s", got.code, got.body)
	}
	h.handOver(other.Key, "42", "43")
	if got := h.github(other.Key, otherBox); got.code != http.StatusNotFound || strings.Contains(got.body, "fake-token") {
		t.Errorf("a Box whose row names an ended task got its value: %d %s", got.code, got.body)
	}
	h.handOver(other.Key, "43", "44")
	h.github(other.Key, otherBox).has(t, http.StatusOK, "fake-token")
}
