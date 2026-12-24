package main

import (
	"strings"
	"testing"
)

// docsEdit gives the task the read of the docs repository, as withDocs does for a whole text.
func docsEdit() map[string]any {
	return map[string]any{"key": "permissions.forge", "value": "\".\": [read]\n\"example-org/docs-site\": [read]\n"}
}

func TestATaskSpecProposalByEditsKeepsTheSameChangeAsTheWholeTextWould(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	v1 := a.startOwn("61")
	if other := a.startOwn("62"); other != v1 {
		t.Fatalf("two own specs differ: %q and %q", v1, other)
	}
	want := withDocs(t, v1)
	byEdits, isErr := a.propose("61", map[string]any{"why": "Read the docs", "target": "task_spec", "edits": []any{docsEdit()}})
	byText, isErrText := a.propose("62", map[string]any{"why": "Read the docs", "target": "task_spec", "text": want})
	if isErr || isErrText || !strings.HasPrefix(byEdits, "Proposed a change to this task's stored prompt over v1.") || !strings.HasPrefix(byText, "Proposed a change to this task's stored prompt over v1.") {
		t.Fatalf("by edits error %v %q, by text error %v %q", isErr, byEdits, isErrText, byText)
	}
	edited, whole := a.taskSpecAsks("61"), a.taskSpecAsks("62")
	if len(edited) != 1 || len(whole) != 1 || edited[0].TaskSpec == nil || whole[0].TaskSpec == nil {
		t.Fatalf("asks %+v and %+v, want one each", edited, whole)
	}
	if e, w := edited[0].TaskSpec, whole[0].TaskSpec; e.Text != want || e.Text != w.Text || e.Base != w.Base || e.File != "task/61" {
		t.Errorf("by edits %+v, by text %+v, want the same text %q over the same base", e, w, want)
	}
}

func TestATaskSpecProposalByEditsThatChangeNothingIsRefusedAsTheSameAsTheCurrentVersion(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.startOwn("61")
	for name, edits := range map[string][]any{
		"a key that is not there": {map[string]any{"key": "harness", "remove": true}},
		"a key set to what it is": {map[string]any{"key": "name", "value": "\"Look around\""}},
	} {
		text, isErr := a.propose("61", map[string]any{"why": "Nothing", "target": "task_spec", "edits": edits})
		if !isErr || !strings.Contains(text, "the same as v1") {
			t.Errorf("%s: error %v, text %q, want a refusal as the same as v1", name, isErr, text)
		}
	}
	if asks := a.taskSpecAsks("61"); len(asks) != 0 {
		t.Errorf("asks %+v, want none", asks)
	}
}

func TestEditsThatDoNotApplyAreRefusedNamingTheirKeyAndKeepNoAsk(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.startOwn("61")
	a.saveSpec(shopWeb, 0, specV1)
	for name, c := range map[string]struct {
		target string
		edit   map[string]any
		says   string
	}{
		"a path through a scalar":     {"task_spec", map[string]any{"key": "prompt.first", "value": "x"}, `"prompt" is not a mapping`},
		"a value that is not YAML":    {"task_spec", map[string]any{"key": "harness", "value": "[grok"}, `edit "harness"`},
		"a key that checks badly":     {"task_spec", map[string]any{"key": "permissions.forge", "value": "\".\": [deploy]"}, "deploy"},
		"a path through a repo list":  {"repo_spec", map[string]any{"key": "hosts.first", "value": "x"}, `"hosts" is not a mapping`},
		"a repo key the parser lacks": {"repo_spec", map[string]any{"key": "nope", "value": "x"}, "nope"},
	} {
		id := "61"
		text, isErr := a.propose(id, map[string]any{"why": "Change it", "target": c.target, "edits": []any{c.edit}})
		if !isErr || !strings.Contains(text, c.says) {
			t.Errorf("%s: error %v, text %q, want a tool error with %q", name, isErr, text, c.says)
		}
	}
	if asks := a.taskSpecAsks("61"); len(asks) != 0 {
		t.Errorf("asks %+v, want none", asks)
	}
}

func TestARepoSpecProposalByEditsSetsTheSetupKeyAndKeepsTheHostsAsTheyWere(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.saveSpec(shopWeb, 0, specFonts)
	text, isErr := a.propose("41", map[string]any{"why": "Name the setup", "target": "repo_spec", "edits": []any{map[string]any{"key": "setup", "value": "make setup"}}})
	if isErr || !strings.HasPrefix(text, "Proposed a change to this repository's settings over v1.") {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	asks := a.asksOf("41")
	if len(asks) != 1 || asks[0].RepoSpec == nil || asks[0].RepoSpec.Base != 1 || asks[0].RepoSpec.Text != specFonts+"setup: make setup\n" {
		t.Fatalf("asks %+v, want one over v1 with %q", asks, specFonts+"setup: make setup\n")
	}
	if again, isErr := a.propose("41", map[string]any{"why": "Name the setup", "target": "repo_spec", "edits": []any{map[string]any{"key": "setup", "value": "make setup"}}}); isErr || !strings.HasPrefix(again, "Proposed a change to this repository's settings over v1.") || len(a.asksOf("41")) != 1 {
		t.Errorf("the same call again: error %v, %q, %d asks", isErr, again, len(a.asksOf("41")))
	}
	same, isErr := a.propose("41", map[string]any{"why": "Hosts", "target": "repo_spec", "edits": []any{map[string]any{"key": "setup", "remove": true}}})
	if !isErr || !strings.Contains(same, "the same as v1") {
		t.Errorf("a removal of a key that is not there: error %v, text %q", isErr, same)
	}
}

func TestASpecWrappedInTheDashesOfAnOldReadIsRefusedAsTwoDocumentsAndTheReadHasNone(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	v1 := a.startOwn("61")
	read, isErr := a.propose("61", nil)
	if isErr || strings.Contains(read, "\n---\n") {
		t.Errorf("error %v, the read holds a line of dashes, which a copy takes for a second document:\n%s", isErr, read)
	}
	text, isErr := a.propose("61", map[string]any{"why": "Read the docs", "target": "task_spec", "text": "---\n" + withDocs(t, v1) + "---\n"})
	if want := "the proposed text has problems: line 11: a second YAML document starts here, and only one is read\n"; !isErr || text != want {
		t.Errorf("error %v, text %q, want %q", isErr, text, want)
	}
}

func TestARepoSpecProposalByEditsLeavesOutAStoredSecretKeyAndNeverWritesOrEchoesASecret(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.saveSpec(shopWeb, 0, oldSpec)
	text, isErr := a.propose("41", map[string]any{"why": "Name the setup", "target": "repo_spec", "edits": []any{map[string]any{"key": "setup", "value": "make setup"}}})
	if isErr || !strings.HasPrefix(text, "Proposed a change to this repository's settings over v1.") {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	want := strings.Replace(oldSpec, "    secret: stored\n", "", 1) + "setup: make setup\n"
	if asks := a.asksOf("41"); len(asks) != 1 || asks[0].RepoSpec == nil || asks[0].RepoSpec.Text != want {
		t.Fatalf("asks %+v, want one with %q", asks, want)
	}
	const value = "hunter2-not-a-real-secret"
	text, isErr = a.propose("41", map[string]any{"why": "Set it", "target": "repo_spec", "edits": []any{map[string]any{"key": "secrets.quay.secret", "value": value}}})
	if !isErr || !strings.Contains(text, secretRefusal) || strings.Contains(text, value) {
		t.Errorf("error %v, text %q, want the secret refusal without the value", isErr, text)
	}
	for _, ask := range a.asksOf("41") {
		if ask.RepoSpec != nil && strings.Contains(ask.RepoSpec.Text, value) {
			t.Errorf("an ask keeps the value: %+v", ask)
		}
	}
}
