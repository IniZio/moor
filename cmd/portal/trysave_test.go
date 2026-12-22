package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const (
	saveV2     = "Save as version 2"
	savedAsV2  = "The candidate is saved as version 2."
	trySave1   = "/api/tries/1/save"
	depVersion = "/api/task-specs/" + depSlug + "/versions"
)

func saveTry(path string) req { return req{method: http.MethodPost, path: path} }

// serviceDraftTry starts Try 1 of the draft depMajors as the service token nightly, through try_start.
func (r *tryRig) serviceDraftTry(mia *browser) string {
	r.t.Helper()
	svc := mia.mint("nightly")
	text, isErr := r.tryStart(svc, map[string]any{"spec": tryOfV1, "cases": []string{"example-org/shop-web"}, "spec_text": depMajors})
	if isErr || !strings.Contains(text, "try 1 started on Dependency check: spec draft against v1\n") {
		r.t.Fatalf("a service token's try_start: error %v, %q", isErr, text)
	}
	return svc
}

type specNow struct {
	Version int
	Text    string
}

func currentDep(t *testing.T, b *browser) specNow {
	t.Helper()
	var cur specNow
	if err := json.Unmarshal([]byte(b.call(get("", "/api/task-specs/"+depSlug)).body), &cur); err != nil {
		t.Fatal(err)
	}
	return cur
}

func TestAServiceTokenStartsADraftTryThroughMCPAndAPersonSavesItsCandidate(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	svc := r.serviceDraftTry(mia)
	arms := r.byArm("1")
	if arms["cand"].Prompt != majorsFirst || arms["cand"].DraftOf != "Dependency check" || arms["base"].SpecVersion != 1 {
		t.Errorf("the arms ran %+v", arms)
	}

	svcPage := r.app.do(asService(http.MethodGet, "/tries/1", svc, ""))
	svcPage.has(t, http.StatusOK, "spec draft against v1")
	svcPage.lacks(t, saveV2)
	r.app.do(asService(http.MethodPost, trySave1, svc, "")).has(t, http.StatusForbidden, "Only a person can do this, not a service token.")

	before := mia.call(get("", "/tries/1"))
	before.has(t, http.StatusOK, saveV2)
	before.lacks(t, savedAsV2)
	mia.call(saveTry(trySave1)).has(t, http.StatusOK, `"version":2`)
	var versions []struct {
		N    int `json:"version"`
		Note string
	}
	if err := json.Unmarshal([]byte(mia.call(get("", depVersion)).body), &versions); err != nil || len(versions) != 2 || versions[0].N != 2 ||
		versions[0].Note != "from Try #1, started by service:nightly" {
		t.Errorf("the versions after the save: %+v, %v", versions, err)
	}
	if cur := currentDep(t, mia); cur.Version != 2 || cur.Text != depMajors {
		t.Errorf("the spec after the save: v%d %q, want the Try's draft", cur.Version, cur.Text)
	}
	after := mia.call(get("", "/tries/1"))
	after.has(t, http.StatusOK, savedAsV2)
	after.lacks(t, saveV2)
}

func TestSavingATrysCandidateOnAStaleBaseChangesNothing(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	mia.call(draftTry(depMajors)).has(t, http.StatusCreated)
	other := strings.Replace(dependencySpec, "Check the dependencies.", "Check the dependencies twice.", 1)
	b, _ := json.Marshal(map[string]any{"base": 1, "text": other})
	mia.call(req{method: http.MethodPut, path: "/api/task-specs/" + depSlug, json: true, body: string(b)}).has(t, http.StatusOK, `"version":2`)

	mia.call(saveTry(trySave1)).has(t, http.StatusConflict, "Not saved. Someone saved v2 while you were editing.")
	if cur := currentDep(t, mia); cur.Version != 2 || cur.Text != other {
		t.Errorf("the spec after a stale save: v%d %q", cur.Version, cur.Text)
	}
	page := mia.call(get("", "/tries/1"))
	page.has(t, http.StatusOK, "Save as version 3")
	page.lacks(t, savedAsV2)
}

func TestATryOfASavedVersionOffersNoSave(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	r.saveDependencyCheck(depMajors)
	mia.call(specTry("/api/tries", `{"spec":"Dependency check","cases":["example-org/shop-web"],"spec_version":1}`)).has(t, http.StatusCreated)
	page := mia.call(get("", "/tries/1"))
	page.has(t, http.StatusOK, "spec v1 against v2")
	page.lacks(t, "Save as version", "saved as version")
	mia.call(saveTry(trySave1)).has(t, http.StatusUnprocessableEntity, "Try #1 has no draft to save.")
}
