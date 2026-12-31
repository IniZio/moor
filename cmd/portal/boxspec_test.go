package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

const boxDocs = "permissions:\n  hosts:\n    - docs.example.org\n"

// specPath is the address of the Box's own lines, by its id so a person who is not its maker reaches it too.
func (h heldRig) specPath() string { return "/api/boxes/" + strconv.FormatInt(h.b.ID, 10) + "/spec" }

func (h heldRig) putSpec(person string, base int, text string) reply {
	b, _ := json.Marshal(map[string]any{"base": base, "text": text})
	return h.do(req{method: http.MethodPut, path: h.specPath(), person: person, json: true, body: string(b)})
}

// savedSpec saves text as kai's next version of the Box's lines and gives that version.
func (h heldRig) savedSpec(t *testing.T, base int, text string) int {
	t.Helper()
	got := h.putSpec("kai", base, text)
	got.has(t, http.StatusOK)
	var out struct{ Version int }
	if err := json.Unmarshal([]byte(got.body), &out); err != nil || out.Version != base+1 {
		t.Fatalf("the save answered %s, want version %d", got.body, base+1)
	}
	return out.Version
}

// boxLine is the rule p gives host by itself, with no credential, as a Box's own line does.
func boxLine(p wire.Policy, host string) bool {
	return slices.ContainsFunc(p.Rules, func(r wire.PolicyRule) bool { return slices.Contains(r.Hosts, host) && r.Credential == "" })
}

func coversHost(p wire.Policy, host string) bool {
	return slices.ContainsFunc(p.Rules, func(r wire.PolicyRule) bool { return slices.Contains(r.Hosts, host) })
}

func TestARepositoryBoxWithNoTaskIsGivenItsOwnLinesAndAnEditAtTheNextRead(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.sql("UPDATE boxes SET repo_host = $2, repo_path = $3 WHERE key = $1", string(h.b.Key), string(shopWeb.Host), string(shopWeb.Path))
	before := h.policyOf(t, h.b.Key, h.box)
	v := h.savedSpec(t, 0, boxDocs+"    - status.example.org\n")
	p := h.policyOf(t, h.b.Key, h.box)
	if !boxLine(p, "docs.example.org") || !boxLine(p, "status.example.org") || !reachesGitHub(p) || p.Version <= before.Version {
		t.Fatalf("after a save the Box is given %+v at version %d, want its lines beside its repository's access above %d", p.Rules, p.Version, before.Version)
	}
	h.savedSpec(t, v, "permissions:\n  hosts:\n    - status.example.org\n")
	next := h.policyOf(t, h.b.Key, h.box)
	if coversHost(next, "docs.example.org") || !boxLine(next, "status.example.org") || next.Version <= p.Version {
		t.Errorf("after an edit without docs.example.org the Box is given %+v at version %d, want only status.example.org above %d", next.Rules, next.Version, p.Version)
	}
}

func TestABoxWithNoRepositoryIsGivenItsOwnLines(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.savedSpec(t, 0, boxDocs)
	if p := h.policyOf(t, h.b.Key, h.box); !boxLine(p, "docs.example.org") || reachesGitHub(p) {
		t.Errorf("a Box with no repository and a line is given %+v, want that line alone", p.Rules)
	}
	got := h.do(get("kai", h.specPath()))
	got.has(t, http.StatusOK)
	var out struct {
		Text    string
		Version int
	}
	if err := json.Unmarshal([]byte(got.body), &out); err != nil || out.Text != boxDocs || out.Version != 1 {
		t.Errorf("the Box's lines read %s, want the text saved as version 1", got.body)
	}
}

func TestABoxWithATaskWorkingInItKeepsItsOwnLines(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.seed(working("41", domain.Running, h.b.Key))
	h.savedSpec(t, 0, boxDocs)
	h.handOver(h.b.Key, "", "41")
	if p := h.policyOf(t, h.b.Key, h.box); !reachesGitHub(p) || !boxLine(p, "docs.example.org") {
		t.Errorf("with a task working in it the Box is given %+v, want the task's access and the Box's line", p.Rules)
	}
}

func TestABoxLineAnOrganisationRuleWithACredentialCoversIsNotGivenEvenWhenStored(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	text := "permissions:\n  hosts:\n    - api.example.com\n    - docs.example.org\n"
	w := domain.TaskSpecWrite{File: "box/" + string(h.b.Key), Text: text, By: "kai", At: time.Now()}
	if _, err := h.store.SaveTaskSpec(context.Background(), w); err != nil {
		t.Fatal(err)
	}
	if p := h.policyOf(t, h.b.Key, h.box); coversHost(p, "api.example.com") || !boxLine(p, "docs.example.org") {
		t.Errorf("a stored line on the staging rule's host is given: %+v", p.Rules)
	}
}

func TestABoxSpecSaveRefusesWhatItMayNotAdd(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	for name, text := range map[string]string{
		"a model vendor's host":                       "permissions:\n  hosts:\n    - api.openai.com\n",
		"a host a credentialed organisation rule has": "permissions:\n  hosts:\n    - api.example.com\n",
		"a key a Box's lines do not take":             "secrets:\n  token:\n    hosts: [docs.example.org]\n",
	} {
		got := h.putSpec("kai", 0, text)
		got.has(t, http.StatusUnprocessableEntity, "errors")
		if name == "a host a credentialed organisation rule has" {
			got.has(t, http.StatusUnprocessableEntity, "staging")
		}
	}
	v := h.savedSpec(t, 0, boxDocs)
	h.putSpec("kai", v-1, "permissions:\n  hosts:\n    - status.example.org\n").has(t, http.StatusConflict, "newest")
	h.putSpec("Mia", v, "permissions:\n  hosts:\n    - status.example.org\n").has(t, http.StatusForbidden, domain.ErrNotBoxOwner.Error())
	h.do(get("Mia", h.specPath())).has(t, http.StatusForbidden)
	if p := h.policyOf(t, h.b.Key, h.box); coversHost(p, "status.example.org") || coversHost(p, "api.openai.com") || coversHost(p, "api.example.com") {
		t.Errorf("a refused save reached the proxy: %+v", p.Rules)
	}
}

func TestABoxsLinesAreNoSavedTask(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.savedSpec(t, 0, boxDocs)
	h.do(get("kai", "/api/task-specs")).lacks(t, "box/", "docs.example.org")
	live, err := h.store.LiveTaskSpecs(context.Background())
	if err != nil || slices.ContainsFunc(live, func(s domain.StoredSpec) bool { return s.File == "box/"+string(h.b.Key) }) {
		t.Errorf("the live saved tasks are %+v, %v, want no Box's lines", live, err)
	}
}
