package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const (
	homeNote = "Saving keeps the saved task only. It does not merge cases-json into the main branch of example-org/team-home."
	bothHead = "draft against v1 · organisation home cases-json against the newest home"
)

// casesJSON is a branch of the home that holds the majors-first skill, which main does not.
func (r *tryRig) casesJSON() domain.Commit {
	r.t.Helper()
	cand, err := r.git.Commit("cases-json", map[string]string{depFile: dependencySpec, prSpecFile: evidenceSpec, majorsFile: majorsSkill})
	if err != nil {
		r.t.Fatal(err)
	}
	return domain.Commit(cand)
}

// tryRead calls try_read as the bearer's agent on /mcp.
func (r *tryRig) tryRead(token string, try int) string {
	r.t.Helper()
	text, isErr := toolText(r.t, r.app.do(personCall(token, "try_read", map[string]any{"try": try})))
	if isErr {
		r.t.Fatalf("try_read refused: %q", text)
	}
	return text
}

func TestATryOfADraftAndAHomeRefRunsTheDraftAtTheBranchAndTheLiveTextAtTheNewestHomeAndItsPageSaysWhatSavingKeeps(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	cand := r.casesJSON()
	mia := r.as(homeWriter)
	body, _ := json.Marshal(map[string]any{"spec": tryOfV1, "cases": []string{"example-org/shop-web"}, "spec_text": depMajors, "home_ref": "cases-json"})
	mia.call(specTry("/api/tries", string(body))).has(t, http.StatusCreated, `"url":"/tries/1"`)

	arms := armsOf(&hookRig{app: r.app, fake: r.gh, portal: r.portal}, r.ids(), cand)
	if len(arms) != 2 {
		t.Fatalf("the arms ran %+v, want one at the branch and one at the newest home", arms)
	}
	if c := arms["cand"]; c.Prompt != majorsFirst || c.DraftOf != "Dependency check" || !strings.Contains(r.skillOf(c.ID, "majors-first"), "majors first") {
		t.Errorf("the candidate ran %q as a draft of %q, with the branch's skill %q", c.Prompt, c.DraftOf, r.skillOf(c.ID, "majors-first"))
	}
	if b := arms["base"]; b.Prompt != "Check the dependencies." || b.SpecVersion != 1 || b.DraftOf != "" || r.skillOf(b.ID, "majors-first") != "" {
		t.Errorf("the baseline ran %q at v%d, a draft of %q, with skill %q, want the live text at the newest home", b.Prompt, b.SpecVersion, b.DraftOf, r.skillOf(b.ID, "majors-first"))
	}

	page := mia.call(get("", "/tries/1"))
	page.has(t, http.StatusOK, "Try #1", bothHead, saveV2, homeNote, "- prompt: Check the dependencies.", "+ prompt: "+majorsFirst)
	page.lacks(t, "spec draft", "home  against")
	var got struct {
		Kind        string
		HomeRef     string `json:"home_ref"`
		BaseRef     string `json:"base_ref"`
		SpecText    string `json:"spec_text"`
		BaseVersion int    `json:"base_version"`
	}
	if err := json.Unmarshal([]byte(mia.call(get("", "/api/tries/1")).body), &got); err != nil ||
		got.Kind != "both" || got.SpecText != depMajors || got.BaseVersion != 1 || got.HomeRef != "cases-json" || got.BaseRef != "" {
		t.Errorf("the Try's JSON %+v, %v", got, err)
	}

	mia.call(saveTry(trySave1)).has(t, http.StatusOK, `"version":2`, "It does not merge cases-json into the main branch of example-org/team-home")
	if cur := currentDep(t, mia); cur.Version != 2 || cur.Text != depMajors {
		t.Errorf("the saved task after the save: v%d %q, want the draft", cur.Version, cur.Text)
	}
	after := mia.call(get("", "/tries/1"))
	after.has(t, http.StatusOK, savedAsV2, homeNote)
	after.lacks(t, saveV2)
}

func TestATryOfASavedVersionAndAHomeRefStartsFromAnAgentAndTryReadNamesBothChanges(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	cand := r.casesJSON()
	mia := r.as(homeWriter)
	r.saveDependencyCheck(depMajors)

	args := map[string]any{"spec": tryOfV1, "cases": []string{"example-org/shop-web"}, "spec_version": 1, "home_ref": "cases-json", "base_ref": "main"}
	text, isErr := r.tryStart(mia.session(), args)
	if want := "try 1 started on Dependency check: v1 against v2 · organisation home cases-json against main\n"; isErr || !strings.Contains(text, want) {
		t.Fatalf("try_start: error %v, %q, want %q", isErr, text, want)
	}
	arms := armsOf(&hookRig{app: r.app, fake: r.gh, portal: r.portal}, r.ids(), cand)
	if c, b := arms["cand"], arms["base"]; len(arms) != 2 || c.SpecVersion != 1 || b.SpecVersion != 2 || b.HomeCommit == "" || b.HomeCommit == c.HomeCommit {
		t.Errorf("the arms ran v%d at home %q and v%d at home %q, want v1 at the branch and the live v2 at main", c.SpecVersion, c.HomeCommit, b.SpecVersion, b.HomeCommit)
	}
	if read := r.tryRead(mia.session(), 1); !strings.Contains(read, "try 1 on Dependency check: v1 against v2 · organisation home cases-json against main\nruns per case and arm: 1\n") {
		t.Errorf("try_read: %q", read)
	}
	page := mia.call(get("", "/tries/1"))
	page.has(t, http.StatusOK, "v1 against v2 · organisation home cases-json against main")
	page.lacks(t, "Save as version")
}

func TestTheTryStartToolDescribesTheHomeRefAsGoingWithTheSavedTaskAndRefusesABaseRefAlone(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	r.saveDependencyCheck(depMajors)
	for name, c := range map[string]struct {
		args map[string]any
		want string
	}{
		"a base ref and no ref": {map[string]any{"spec": tryOfV1, "cases": []string{"example-org/shop-web"}, "spec_version": 1, "base_ref": "main"}, "home_ref: name the home ref to try\n"},
	} {
		if text, isErr := r.tryStart(mia.session(), c.args); !isErr || text != c.want {
			t.Errorf("%s: error %v, %q, want %q", name, isErr, text, c.want)
		}
	}
	desc := r.tryStartDescriptions(mia.session())
	for _, text := range []string{desc["try_start"], desc["home_ref"]} {
		if strings.Contains(text, "instead of") || !strings.Contains(text, "saved task") {
			t.Errorf("the description %q says the home ref replaces the saved task or leaves it out", text)
		}
	}
	if !strings.Contains(desc["home_ref"], "spec_version") || !strings.Contains(desc["home_ref"], "spec_text") {
		t.Errorf("home_ref is described as %q, want it to say it goes with spec_version or spec_text", desc["home_ref"])
	}
}

func TestTheSameRetryKeyWithTheSameDraftAndHomeRefReturnsTheSameTryAndAnotherHomeRefIsRefused(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	r.casesJSON()
	if _, err := r.git.Commit("cases-yaml", map[string]string{depFile: dependencySpec, prSpecFile: evidenceSpec, majorsFile: majorsSkill + "# yaml\n"}); err != nil {
		t.Fatal(err)
	}
	mia := r.as(homeWriter)
	args := withKey(map[string]any{"spec": tryOfV1, "cases": []string{"example-org/shop-web"}, "spec_text": depMajors, "home_ref": "cases-json"}, "both-try")

	first, isErr := r.tryStart(mia.session(), args)
	if isErr {
		t.Fatalf("try_start refused: %q", first)
	}
	ids := r.ids()
	if again, isErr := r.tryStart(mia.session(), args); isErr || again != first {
		t.Errorf("the key sent again with the same draft and ref: error %v, %q, want the first answer %q", isErr, again, first)
	}
	if got := r.ids(); !slices.Equal(got, ids) || len(got) != 2 {
		t.Errorf("tasks %v after the retry, want the same two %v", got, ids)
	}
	r.refusesAKeyWithOtherValues(t, mia.session())
	if got := r.ids(); len(got) != 2 {
		t.Errorf("tasks %v after the refused calls", got)
	}
}

// refusesAKeyWithOtherValues fails unless the key "both-try", which started Try 1 of a draft and a home ref, refuses each
// start that names other values.
func (r *tryRig) refusesAKeyWithOtherValues(t *testing.T, token string) {
	t.Helper()
	const clash = "key: this key already started Try #1 with different values. Use a new key to start another\n"
	for name, other := range map[string]map[string]any{
		"another home ref":   withKey(map[string]any{"spec": tryOfV1, "cases": []string{"example-org/shop-web"}, "spec_text": depMajors, "home_ref": "cases-yaml"}, "both-try"),
		"a base ref added":   withKey(map[string]any{"spec": tryOfV1, "cases": []string{"example-org/shop-web"}, "spec_text": depMajors, "home_ref": "cases-json", "base_ref": "main"}, "both-try"),
		"no home ref at all": withKey(map[string]any{"spec": tryOfV1, "cases": []string{"example-org/shop-web"}, "spec_text": depMajors}, "both-try"),
	} {
		if text, isErr := r.tryStart(token, other); !isErr || text != clash {
			t.Errorf("%s: error %v, %q, want %q", name, isErr, text, clash)
		}
	}
}

// tryStartDescriptions is what /mcp tells an agent of try_start and of its home_ref argument, under those names.
func (r *tryRig) tryStartDescriptions(token string) map[string]string {
	r.t.Helper()
	q := req{
		method: http.MethodPost, path: "/mcp", json: true, body: `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		headers: map[string]string{"Accept": "application/json, text/event-stream", "Authorization": "Bearer " + token},
	}
	var data string
	for _, l := range strings.Split(r.app.do(q).body, "\n") {
		if d, ok := strings.CutPrefix(l, "data: "); ok {
			data = d
		}
	}
	var msg struct {
		Result struct {
			Tools []struct {
				Name, Description string
				InputSchema       struct {
					Properties map[string]struct{ Description string }
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(data), &msg); err != nil {
		r.t.Fatalf("tools/list: %v", err)
	}
	out := map[string]string{}
	for _, tool := range msg.Result.Tools {
		if tool.Name == "try_start" {
			out["try_start"], out["home_ref"] = tool.Description, tool.InputSchema.Properties["home_ref"].Description
		}
	}
	return out
}
