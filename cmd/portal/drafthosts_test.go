package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const depGrant = "permissions:\n  forge:\n    \".\": [push, pull_request]\n"

// depWithHosts is the dependency spec granting the advisories host beside its forge grant.
var depWithHosts = strings.Replace(dependencySpec, depGrant, depGrant+"  hosts:\n    - "+advisoryHost+"\n", 1)

// draftHostsRig saves depWithHosts as v2 of the dependency spec, starts a draft Try of text against it, and gives the
// hosts each arm's task holds.
func draftHostsRig(t *testing.T, text string) map[string][]string {
	t.Helper()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	b, _ := json.Marshal(map[string]any{"base": 1, "text": depWithHosts})
	mia.call(req{method: http.MethodPut, path: "/api/task-specs/" + depSlug, json: true, body: string(b)}).has(t, http.StatusOK, `"version":2`)
	mia.call(draftTry(text)).has(t, http.StatusCreated, `"url":"/tries/1"`)
	return armHosts(t, r, "1")
}

// armHosts are the hosts each arm's task of Try id holds, as the proxy and the start record read them.
func armHosts(t *testing.T, r *tryRig, id string) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for arm, tk := range r.byArm(id) {
		hosts, err := grantedHosts(context.Background(), r.app.store(), tk)
		if err != nil {
			t.Fatal(err)
		}
		lines := []string{}
		for _, h := range hosts {
			lines = append(lines, h.String())
		}
		out[arm] = lines
	}
	return out
}

func TestADraftTryCandidateHoldsTheBaseHostsOnlyWhenItsHostsAreTheBases(t *testing.T) {
	t.Parallel()
	base := []string{advisoryHost + ": GET|HEAD /**"}
	prompt := strings.Replace(depWithHosts, "Check the dependencies.", majorsFirst, 1)
	reordered := strings.Replace(prompt, depGrant+"  hosts:\n    - "+advisoryHost+"\n",
		"permissions:\n  # the advisories feed\n  hosts:\n    - "+advisoryHost+"\n  forge:\n    \".\": [push, pull_request]\n", 1)
	if reordered == prompt {
		t.Fatal("the reordered draft is the prompt draft")
	}
	for _, c := range []struct {
		name, text string
		want       []string
	}{
		{"the prompt alone changed", prompt, base},
		{"a host added", strings.Replace(prompt, "    - "+advisoryHost+"\n", "    - "+advisoryHost+"\n    - other.example.org\n", 1), []string{}},
		{"the host removed", depMajors, []string{}},
		{"comments and key order in permissions", reordered, base},
		{"only the forge grant changed", strings.Replace(prompt, "[push, pull_request]", "[push]", 1), base},
		{"the forge grant changed and a host added", strings.Replace(strings.Replace(prompt, "[push, pull_request]", "[push]", 1), "    - "+advisoryHost+"\n", "    - "+advisoryHost+"\n    - other.example.org\n", 1), []string{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := draftHostsRig(t, c.text)
			if !slices.Equal(got["cand"], c.want) {
				t.Errorf("the candidate holds hosts %q, want %q", got["cand"], c.want)
			}
			if !slices.Equal(got["base"], base) {
				t.Errorf("the baseline holds hosts %q, want %q", got["base"], base)
			}
		})
	}
}

// A saved version tried against the live one holds its own version's hosts, as any task of a saved spec does.
func TestASavedVersionTryHoldsEachVersionsOwnHosts(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	b, _ := json.Marshal(map[string]any{"base": 1, "text": depWithHosts})
	mia.call(req{method: http.MethodPut, path: "/api/task-specs/" + depSlug, json: true, body: string(b)}).has(t, http.StatusOK, `"version":2`)
	mia.call(specTry("/api/tries", `{"spec":"Dependency check","cases":["example-org/shop-web"],"spec_version":1}`)).has(t, http.StatusCreated)
	got := armHosts(t, r, "1")
	if want := []string{advisoryHost + ": GET|HEAD /**"}; len(got["cand"]) != 0 || !slices.Equal(got["base"], want) {
		t.Errorf("v1 holds %q and v2 %q, want none and %q", got["cand"], got["base"], want)
	}
}

// The start record of a draft's task names the hosts its Box reaches.
func TestADraftTasksStartRecordNamesTheBaseHostsItHolds(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	b, _ := json.Marshal(map[string]any{"base": 1, "text": depWithHosts})
	mia.call(req{method: http.MethodPut, path: "/api/task-specs/" + depSlug, json: true, body: string(b)}).has(t, http.StatusOK, `"version":2`)
	mia.call(draftTry(strings.Replace(depWithHosts, "Check the dependencies.", majorsFirst, 1))).has(t, http.StatusCreated)
	none := func(context.Context, domain.Repo) (domain.WarmHead, error) { return domain.WarmHead{}, nil }
	l, err := taskLocks(r.app.store(), fixedSource{}, none)(context.Background(), r.byArm("1")["cand"], domain.Lock{Unknown: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{advisoryHost + ": GET|HEAD /**"}; !slices.Equal(l.Hosts, want) {
		t.Fatalf("the start record holds hosts %q, want %q", l.Hosts, want)
	}
}
