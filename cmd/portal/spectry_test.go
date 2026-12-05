package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

const (
	depSlug     = "dependency-check"
	depTryPath  = "/api/task-specs/" + depSlug + "/try"
	majorsFirst = "Check the dependencies, majors first."
)

var depMajors = strings.Replace(dependencySpec, "Check the dependencies.", majorsFirst, 1)

func specTry(path, body string) req {
	return req{method: http.MethodPost, path: path, json: true, body: body}
}

func draftTry(text string) req {
	b, _ := json.Marshal(map[string]string{"text": text, "input": "example-org/shop-web"})
	return specTry(depTryPath, string(b))
}

// byArm reads the Try's tasks by arm from its JSON.
func (r *tryRig) byArm(id string) map[string]domain.Task {
	r.t.Helper()
	var got struct{ Rows []struct{ Arm, Task string } }
	if err := json.Unmarshal([]byte(r.as(homeWriter).call(get("", "/api/tries/"+id)).body), &got); err != nil {
		r.t.Fatal(err)
	}
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
	out := map[string]domain.Task{}
	for _, row := range got.Rows {
		out[row.Arm] = h.load(row.Task)
	}
	if len(out) != 2 {
		r.t.Fatalf("the Try ran %+v, want one task per arm", got.Rows)
	}
	return out
}

// sameButSpec fails unless the two arms' start records, which their locks are made from, differ only in what the
// spec sets (the prompt, the version, the draft mark) and in what names each task (its id, event rev and group).
func sameButSpec(t *testing.T, cand, base domain.Task) {
	t.Helper()
	norm := func(tk domain.Task) domain.Task {
		ev := *tk.Event
		ev.Rev, ev.Group = "", ""
		tk.ID, tk.Event, tk.CreatedAt, tk.Prompt, tk.SpecVersion, tk.DraftOf = "", &ev, time.Time{}, "", 0, ""
		return tk
	}
	a, b := reflect.ValueOf(norm(cand)), reflect.ValueOf(norm(base))
	for i := range a.NumField() {
		if !reflect.DeepEqual(a.Field(i).Interface(), b.Field(i).Interface()) {
			t.Errorf("the arms differ in %s: %+v against %+v", a.Type().Field(i).Name, a.Field(i).Interface(), b.Field(i).Interface())
		}
	}
	if cand.HomeCommit == "" || cand.Repo != shopWeb {
		t.Errorf("the candidate ran at home %q on %s", cand.HomeCommit, cand.Repo)
	}
}

func TestADraftSpecTryRunsTwoArmsThatDifferOnlyInTheSpec(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "", specsInMoor)
	mia := r.as(homeWriter)
	mia.call(draftTry(depMajors)).has(t, http.StatusCreated, `"url":"/tries/1"`)
	arms := r.byArm("1")
	cand, base := arms["cand"], arms["base"]
	if cand.Prompt != majorsFirst || cand.SpecVersion != 0 || cand.DraftOf != "Dependency check" {
		t.Errorf("the candidate ran %q at v%d, a draft of %q", cand.Prompt, cand.SpecVersion, cand.DraftOf)
	}
	if base.Prompt != "Check the dependencies." || base.SpecVersion != 1 || base.DraftOf != "" {
		t.Errorf("the baseline ran %q at v%d, a draft of %q", base.Prompt, base.SpecVersion, base.DraftOf)
	}
	sameButSpec(t, cand, base)
	if !cand.Measured() || !base.Measured() {
		t.Error("a spec Try's tasks are not measured, so they would write to the forge")
	}

	page := mia.call(get("", "/tries/1"))
	page.has(t, http.StatusOK, "Try #1", "spec draft against v1", "- prompt: Check the dependencies.", "+ prompt: "+majorsFirst)
	page.lacks(t, "home  against")
	var got struct {
		Kind        string
		SpecText    string `json:"spec_text"`
		BaseVersion int    `json:"base_version"`
	}
	if err := json.Unmarshal([]byte(mia.call(get("", "/api/tries/1")).body), &got); err != nil || got.Kind != "spec" || got.SpecText != depMajors || got.BaseVersion != 1 {
		t.Errorf("the Try's JSON %+v, %v", got, err)
	}
}

func TestASpecTryOfASavedVersionRunsAgainstTheLiveVersion(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "", specsInMoor)
	mia := r.as(homeWriter)
	b, _ := json.Marshal(map[string]any{"base": 1, "text": depMajors, "note": "majors first"})
	mia.call(req{method: http.MethodPut, path: "/api/task-specs/" + depSlug, json: true, body: string(b)}).has(t, http.StatusOK, `"version":2`)

	body := `{"spec":"Dependency check","cases":["example-org/shop-web"],"spec_version":1}`
	mia.call(specTry("/api/tries", body)).has(t, http.StatusCreated)
	arms := r.byArm("1")
	if arms["cand"].SpecVersion != 1 || arms["base"].SpecVersion != 2 || arms["cand"].Prompt != "Check the dependencies." || arms["base"].Prompt != majorsFirst {
		t.Errorf("the arms ran v%d %q and v%d %q, want v1 against the live v2", arms["cand"].SpecVersion, arms["cand"].Prompt, arms["base"].SpecVersion, arms["base"].Prompt)
	}
	if arms["cand"].DraftOf != "" {
		t.Errorf("a saved version ran as a draft of %q", arms["cand"].DraftOf)
	}
	sameButSpec(t, arms["cand"], arms["base"])
	mia.call(get("", "/tries/1")).has(t, http.StatusOK, "spec v1 against v2", "- prompt: "+majorsFirst, "+ prompt: Check the dependencies.")

	mia.call(specTry("/api/tries", `{"spec":"Dependency check","cases":["example-org/shop-web"],"spec_version":9}`)).
		has(t, http.StatusUnprocessableEntity, "The Try cannot start: Dependency check has no v9.")
}

func TestASpecTryRefusesADraftTheCheckerRefusesAndAMixedChangeBeforeStarting(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "", specsInMoor)
	mia := r.as(homeWriter)
	broken := "name: Dependency check\n"
	_, err := taskSpecParser{}.Parse(broken)
	var invalid *domain.InvalidSettingsError
	if !errors.As(err, &invalid) || len(invalid.Problems) == 0 {
		t.Fatalf("the checker took %q: %v", broken, err)
	}
	mia.call(draftTry(broken)).has(t, http.StatusUnprocessableEntity, invalid.Problems[0].Message)
	mixed := `{"spec":"Dependency check","cases":["example-org/shop-web"],"home_ref":"main","spec_version":1}`
	mia.call(specTry("/api/tries", mixed)).has(t, http.StatusUnprocessableEntity, "The Try cannot start: a Try changes the home ref or the task spec, not both.")
	if ids := r.ids(); len(ids) != 0 {
		t.Errorf("tasks %v after refused Tries", ids)
	}
}

// Who may start a spec Try is who may start a task from that spec on the case's repository.
func TestAReaderCannotStartASpecTry(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "", specsInMoor)
	ben := r.as(tryReader)
	why := "You can read example-org/shop-web but not push to it, so you cannot start tasks on it."
	ben.call(draftTry(depMajors)).has(t, http.StatusForbidden, why)
	b, _ := json.Marshal(map[string]any{"spec": "Dependency check", "cases": []string{"example-org/shop-web"}, "spec_text": depMajors})
	ben.call(specTry("/api/tries", string(b))).has(t, http.StatusForbidden, why)
	ungranted := strings.Replace(depMajors, "permissions:\n  forge:\n    \".\": [push, pull_request]\n", "", 1)
	if ungranted == depMajors {
		t.Fatal("the draft still grants")
	}
	ben.call(draftTry(ungranted)).has(t, http.StatusForbidden, why)
	if ids := r.ids(); len(ids) != 0 {
		t.Errorf("tasks %v after a reader's Tries", ids)
	}
}

func TestTheSavedTaskEditorOffersASpecTryOnlyWhileTasksStartFromMoor(t *testing.T) {
	t.Parallel()
	moor := newTryRigWith(t, "", specsInMoor)
	moor.as(homeWriter).call(get("", "/task-specs/"+depSlug)).has(t, http.StatusOK, `hx-post="`+depTryPath+`"`, "Try on")

	home := newTryRig(t)
	mia := home.as(homeWriter)
	const off = "Try on versions needs saved tasks read from moor."
	page := mia.call(get("", "/task-specs/"+depSlug))
	page.has(t, http.StatusOK, off)
	page.lacks(t, `hx-post="`+depTryPath+`"`)
	mia.call(draftTry(depMajors)).has(t, http.StatusUnprocessableEntity, off)
	mia.call(specTry("/api/tries", `{"spec":"Dependency check","cases":["example-org/shop-web"],"spec_version":1}`)).has(t, http.StatusUnprocessableEntity, off)
	if ids := home.ids(); len(ids) != 0 {
		t.Errorf("tasks %v in home mode", ids)
	}
}

// The live version is read once at the start: a candidate that is that version, or a draft of the same text, has
// nothing to compare.
func TestASpecTryRefusesACandidateThatIsTheBaseline(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "", specsInMoor)
	mia := r.as(homeWriter)
	mia.call(specTry("/api/tries", `{"spec":"Dependency check","cases":["example-org/shop-web"],"spec_version":1}`)).
		has(t, http.StatusUnprocessableEntity, "The Try cannot start: the candidate and the baseline are the same version.")
	mia.call(draftTry(dependencySpec)).
		has(t, http.StatusUnprocessableEntity, "The Try cannot start: the draft is the text of v1.")
	if ids := r.ids(); len(ids) != 0 {
		t.Errorf("tasks %v after Tries with nothing to compare", ids)
	}
}

// A Try starts nothing its starter could not: a draft that grants a repository they cannot start tasks on is refused.
func TestASpecTryRefusesADraftThatGrantsARepositoryTheStarterCannotReach(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "", specsInMoor)
	wider := strings.Replace(dependencySpec, "\".\": [push, pull_request]", "\".\": [push, pull_request]\n    example-org/payroll: [read]", 1)
	if wider == dependencySpec {
		t.Fatal("the draft grants nothing more")
	}
	r.as(homeWriter).call(draftTry(wider)).has(t, http.StatusForbidden,
		"This change grants read on example-org/payroll, which you cannot grant: example-org/payroll is not among the repositories you reach through the app.")
	if ids := r.ids(); len(ids) != 0 {
		t.Errorf("tasks %v after a draft that grants too much", ids)
	}
}

// The Try page draws the draft, which anyone who starts a Try writes, as text.
func TestASpecTryPageShowsTheDraftAsText(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "", specsInMoor)
	mia := r.as(homeWriter)
	marked := strings.Replace(dependencySpec, "Check the dependencies.", "'<img src=x onerror=alert(1)>'", 1)
	mia.call(draftTry(marked)).has(t, http.StatusCreated)
	page := mia.call(get("", "/tries/1"))
	page.has(t, http.StatusOK, "+ prompt: &#39;&lt;img src=x onerror=alert(1)&gt;&#39;")
	page.lacks(t, "<img src=x")
}

func TestASpecTryOfADeletedTaskStartsNothing(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "", specsInMoor)
	mia := r.as(homeWriter)
	mia.call(req{method: http.MethodDelete, path: "/api/task-specs/" + depSlug + "?base=1"}).has(t, http.StatusOK)
	mia.call(specTry("/api/tries", `{"spec":"Dependency check","cases":["example-org/shop-web"],"spec_version":1}`)).
		has(t, http.StatusUnprocessableEntity, "The Try cannot start: Dependency check has no live version to try against.")
	mia.call(draftTry(depMajors)).has(t, http.StatusUnprocessableEntity, "The Try cannot start: dependency-check has no live version to try against.")
	if ids := r.ids(); len(ids) != 0 {
		t.Errorf("tasks %v after Tries of a deleted task", ids)
	}
}
