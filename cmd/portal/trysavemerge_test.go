package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// moved is the dependency check with its schedule moved, a change apart from a draft of depMajors's prompt.
var moved = strings.Replace(dependencySpec, "0 6 * * 1", "0 7 * * 1", 1)

func TestSavingATrysCandidateOnAMovedBaseKeepsTheNewestChangesWhenTheyAreApart(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	mia.call(draftTry(depMajors)).has(t, http.StatusCreated)
	mia.call(putDepSpec(1, moved)).has(t, http.StatusOK, `"version":2`)

	mia.call(saveTry(trySave1)).has(t, http.StatusOK, `"version":3`, `"merged_onto":2`)
	want := strings.Replace(moved, "Check the dependencies.", majorsFirst, 1)
	if cur := currentDep(t, mia); cur.Version != 3 || cur.Text != want {
		t.Errorf("the spec after the save: v%d %q, want both changes in v3", cur.Version, cur.Text)
	}
	var versions []struct {
		N    int `json:"version"`
		Note string
	}
	if err := json.Unmarshal([]byte(mia.call(get("", depVersion)).body), &versions); err != nil || len(versions) != 3 ||
		!strings.Contains(versions[0].Note, "from Try #1") || !strings.Contains(versions[0].Note, "merged onto v2") {
		t.Errorf("the versions after the save: %+v, %v", versions, err)
	}
}

func TestSavingAnEditorDraftOnAMovedBaseSaysWhatItKept(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	mia.call(putDepSpec(1, moved)).has(t, http.StatusOK, `"version":2`)
	b, _ := json.Marshal(map[string]any{"base": 1, "text": depMajors})
	mia.call(req{method: http.MethodPut, path: "/api/task-specs/" + depSlug, body: string(b), json: true, headers: map[string]string{"HX-Request": "true"}}).
		has(t, http.StatusOK, "Saved as v3. v2&#39;s changes are kept.")
	if cur := currentDep(t, mia); cur.Version != 3 || !strings.Contains(cur.Text, "0 7 * * 1") || !strings.Contains(cur.Text, majorsFirst) {
		t.Errorf("the spec after the save: v%d %q", cur.Version, cur.Text)
	}
}

func TestATrysPageOverAMovedBaseOffersTheVersionTheSaveWouldMake(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	mia.call(draftTry(depMajors)).has(t, http.StatusCreated)
	mia.call(putDepSpec(1, moved)).has(t, http.StatusOK, `"version":2`)

	page := mia.call(get("", "/tries/1"))
	page.has(t, http.StatusOK, "Save as version 3")
	page.lacks(t, saveV2, "saved as version")
}

func TestATrysPageAfterAMergedSaveSaysWhichVersionItWasSavedAsAndOffersNoSave(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	mia.call(draftTry(depMajors)).has(t, http.StatusCreated)
	mia.call(putDepSpec(1, moved)).has(t, http.StatusOK, `"version":2`)
	mia.call(saveTry(trySave1)).has(t, http.StatusOK, `"version":3`, `"merged_onto":2`)

	page := mia.call(get("", "/tries/1"))
	page.has(t, http.StatusOK, "The candidate is saved as version 3.")
	page.lacks(t, "Save as version")

	later := strings.Replace(moved, "Check the dependencies.", "Check the dependencies, quietly.", 1)
	mia.call(putDepSpec(3, later)).has(t, http.StatusOK, `"version":4`)
	again := mia.call(get("", "/tries/1"))
	again.has(t, http.StatusOK, "The candidate is saved as version 3.")
	again.lacks(t, "Save as version")
}

func TestAMergedTrySaveFromThePageToastsWhatItKeptAndShowsTheDraftSaved(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	mia.call(draftTry(depMajors)).has(t, http.StatusCreated)
	mia.call(putDepSpec(1, moved)).has(t, http.StatusOK, `"version":2`)

	saved := mia.call(req{method: http.MethodPost, path: trySave1, headers: map[string]string{"HX-Request": "true"}})
	saved.has(t, http.StatusOK, "Saved as v3. v2&#39;s changes are kept.", "The candidate is saved as version 3.")
	saved.lacks(t, "Save as version")
	if got := saved.header.Get("HX-Reswap"); got != "none" {
		t.Errorf("HX-Reswap = %q, want none so the toast and the saved line swap out of band", got)
	}
}
