package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

const msgBadKeyText = "The key is at most 128 characters, with no control characters.\n"

const tryOfV1 = "Dependency check"

// tryStart calls try_start as the bearer's agent on /mcp.
func (r *tryRig) tryStart(token string, args map[string]any) (string, bool) {
	r.t.Helper()
	return toolText(r.t, r.app.do(personCall(token, "try_start", args)))
}

// toolNames lists the tools an MCP server lists to bearer on path.
func (r *tryRig) toolNames(path, token string) []string {
	r.t.Helper()
	q := req{
		method: http.MethodPost, path: path, json: true, body: `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		headers: map[string]string{"Accept": "application/json, text/event-stream", "Authorization": "Bearer " + token},
	}
	got := r.app.do(q)
	var data string
	for _, l := range strings.Split(got.body, "\n") {
		if d, ok := strings.CutPrefix(l, "data: "); ok {
			data = d
		}
	}
	var msg struct {
		Result struct{ Tools []struct{ Name string } }
	}
	if err := json.Unmarshal([]byte(data), &msg); err != nil {
		r.t.Fatalf("tools/list on %s: %d %s", path, got.code, got.body)
	}
	var names []string
	for _, tool := range msg.Result.Tools {
		names = append(names, tool.Name)
	}
	return names
}

var savedTry = map[string]any{"spec": tryOfV1, "cases": []string{"example-org/shop-web"}, "spec_version": 1}

func withKey(args map[string]any, key string) map[string]any {
	out := map[string]any{"key": key}
	for k, v := range args {
		out[k] = v
	}
	return out
}

func TestAPersonStartsATryOnASavedSpecVersionFromAnMCPClientAndBothArmsStartOnThePinnedCommit(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	r.saveDependencyCheck(depMajors)

	text, isErr := r.tryStart(mia.session(), savedTry)
	if isErr {
		t.Fatalf("try_start refused: %q", text)
	}
	arms := r.byArm("1")
	for _, want := range []string{
		"try 1 started on Dependency check: spec v1 against v2\n",
		"cand\texample-org/shop-web\ttask " + string(arms["cand"].ID) + "\n",
		"base\texample-org/shop-web\ttask " + string(arms["base"].ID) + "\n",
		"read the comparison: https://portal.example.test/tries/1\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the answer lacks %q:\n%s", want, text)
		}
	}
	for arm, tk := range arms {
		if tk.Commit != shopHead {
			t.Errorf("the %s arm starts on %q, want the pinned default-branch commit %s", arm, tk.Commit, shopHead)
		}
	}
	if arms["cand"].SpecVersion != 1 || arms["base"].SpecVersion != 2 {
		t.Errorf("the arms ran v%d and v%d, want v1 against the live v2", arms["cand"].SpecVersion, arms["base"].SpecVersion)
	}
	mia.call(get("", "/tries/1")).has(t, http.StatusOK, "spec v1 against v2")
}

func TestTheSameRetryKeyReturnsTheSameTryAndStartsNothing(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	r.saveDependencyCheck(depMajors)
	args := withKey(savedTry, "nightly-try")

	first, isErr := r.tryStart(mia.session(), args)
	if isErr {
		t.Fatalf("try_start refused: %q", first)
	}
	ids := r.ids()
	again, isErr := r.tryStart(mia.session(), args)
	if isErr || again != first {
		t.Errorf("a second call with the key: error %v, %q, want the first answer %q", isErr, again, first)
	}
	if got := r.ids(); !slices.Equal(got, ids) || len(got) != 2 {
		t.Errorf("tasks %v after the retry, want the same two %v", got, ids)
	}
	mia.call(get("", "/tries/2")).has(t, http.StatusNotFound)

	other := withKey(map[string]any{"spec": tryOfV1, "cases": []string{"example-org/shop-web"}, "spec_text": depMajors + "# again\n"}, "nightly-try")
	text, isErr := r.tryStart(mia.session(), other)
	if want := "key: this key already started Try #1 with different values. Use a new key to start another\n"; !isErr || text != want {
		t.Errorf("the key with other arguments: error %v, %q, want %q", isErr, text, want)
	}
	if text, isErr := r.tryStart(mia.session(), withKey(savedTry, strings.Repeat("k", 129))); !isErr || text != msgBadKeyText {
		t.Errorf("a long key: error %v, %q, want %q", isErr, text, msgBadKeyText)
	}
	if got := r.ids(); len(got) != 2 {
		t.Errorf("tasks %v after the refused calls", got)
	}
}

func TestTheTaskScopeDoesNotListTryStartAndAServiceTokenStartsATry(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	r.saveDependencyCheck(depMajors)
	mia.call(startJSON("", "example-org/shop-web", "Look around")).has(t, http.StatusCreated)
	before := r.ids()
	if len(before) != 1 {
		t.Fatalf("tasks %v, want the one started by hand", before)
	}

	if names := r.toolNames("/internal/tasks/"+before[0]+"/mcp", r.app.taskToken(before[0])); slices.Contains(names, "try_start") || len(names) == 0 {
		t.Errorf("the task scope lists %v", names)
	}
	if names := r.toolNames("/mcp", mia.session()); !slices.Contains(names, "try_start") {
		t.Errorf("a person's scope lists %v, want try_start", names)
	}
	svc := mia.mint("nightly")
	if text, isErr := r.tryStart(svc, savedTry); isErr || !strings.Contains(text, "try 1 started on Dependency check: spec v1 against v2\n") {
		t.Errorf("a service token: error %v, %q", isErr, text)
	}
	if got := r.ids(); len(got) != len(before)+2 {
		t.Errorf("tasks %v after a service token's Try, want %v and one per arm", got, before)
	}
}

func TestATryStartRefusesBadArgumentsByNamingThemAndAReaderAsThePageDoes(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	r.saveDependencyCheck(depMajors)
	for name, c := range map[string]struct {
		args map[string]any
		want string
	}{
		"no spec":          {map[string]any{"spec": "", "cases": []string{"example-org/shop-web"}, "spec_version": 1}, "spec: name the saved task\n"},
		"no cases":         {map[string]any{"spec": tryOfV1, "cases": []string{}, "spec_version": 1}, "cases: give 1 to 20 cases\n"},
		"too many runs":    {map[string]any{"spec": tryOfV1, "cases": []string{"example-org/shop-web"}, "spec_version": 1, "runs": 9}, "runs: run each case 1 to 5 times per arm\n"},
		"no change":        {map[string]any{"spec": tryOfV1, "cases": []string{"example-org/shop-web"}}, "home_ref: name the home ref to try\n"},
		"both changes":     {map[string]any{"spec": tryOfV1, "cases": []string{"example-org/shop-web"}, "home_ref": "main", "spec_version": 1}, "home_ref: a Try changes the home ref or the saved task, not both\n"},
		"text and version": {map[string]any{"spec": tryOfV1, "cases": []string{"example-org/shop-web"}, "spec_text": depMajors, "spec_version": 1}, "spec_text: give the candidate saved task as text or as a saved version, one of the two\n"},
		"same version":     {map[string]any{"spec": tryOfV1, "cases": []string{"example-org/shop-web"}, "spec_version": 2}, "spec_version: the candidate and the baseline are the same version\n"},
		"no such version":  {map[string]any{"spec": tryOfV1, "cases": []string{"example-org/shop-web"}, "spec_version": 9}, "The Try cannot start: Dependency check has no v9.\n"},
	} {
		if text, isErr := r.tryStart(mia.session(), c.args); !isErr || text != c.want {
			t.Errorf("%s: error %v, %q, want %q", name, isErr, text, c.want)
		}
	}
	ben := r.as(tryReader)
	why := "This change grants push and pull_request on example-org/shop-web, which you cannot grant: You can read example-org/shop-web but not push to it, so you cannot start tasks on it.\n"
	if text, isErr := r.tryStart(ben.session(), savedTry); !isErr || text != why {
		t.Errorf("a reader: error %v, %q, want %q", isErr, text, why)
	}
	if got := r.ids(); len(got) != 0 {
		t.Errorf("tasks %v after refused calls", got)
	}
}
