package domain_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func edits(keys ...string) []domain.SpecEdit {
	var out []domain.SpecEdit
	for _, k := range keys {
		out = append(out, domain.SpecEdit{Key: k, Value: "x"})
	}
	return out
}

// The two ways a thread changes a repository's settings are two rows of one rule: the link may write the slack key, a
// held repository's edits every key of its settings, and nothing else is on either row, however the key is written.
func TestEachReachOfAThreadMayWriteItsKeysAndNoOther(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		reach domain.ThreadReach
		keys  []string
		off   string
	}{
		{"link, its line", domain.ReachLink, []string{"slack"}, ""},
		{"link, setup", domain.ReachLink, []string{"setup"}, "setup"},
		{"held, its line", domain.ReachHeld, []string{"setup"}, ""},
		{"held, setup twice", domain.ReachHeld, []string{"setup", "setup"}, ""},
		{"held, slack", domain.ReachHeld, []string{"slack"}, ""},
		{"held, hosts beside setup", domain.ReachHeld, []string{"setup", "hosts"}, ""},
		{"held, read", domain.ReachHeld, []string{"read"}, ""},
		{"held, below secrets", domain.ReachHeld, []string{"secrets.deploy"}, "secrets.deploy"},
		{"held, a key off the settings", domain.ReachHeld, []string{"hosts", "permissions"}, "permissions"},
		{"held, prompts", domain.ReachHeld, []string{"prompts.permissions"}, "prompts.permissions"},
		{"held, another case", domain.ReachHeld, []string{"Setup"}, "Setup"},
		{"held, below setup", domain.ReachHeld, []string{"setup.hosts"}, "setup.hosts"},
		{"held, out of setup", domain.ReachHeld, []string{"setup..hosts"}, "setup..hosts"},
		{"held, padded", domain.ReachHeld, []string{" setup"}, " setup"},
	}
	for _, c := range cases {
		got := c.reach.KeysRefusal(threadWeb, edits(c.keys...))
		if (got != "") != (c.off != "") {
			t.Errorf("%s: refusal %q, want refused for %q", c.name, got, c.off)
			continue
		}
		if c.off != "" && (!strings.Contains(got, "\""+c.off+"\"") || !strings.Contains(got, "Settings page") || !strings.Contains(got, threadWeb.String())) {
			t.Errorf("%s: refusal %q, want it to name %q, the repository and the Settings page", c.name, got, c.off)
		}
	}
}

// A thread holds a repository when its access list names it with some action: never the home it stands in, one it
// merely names, or one it holds nothing on; and a task with a repository of its own holds none beside it.
func TestAThreadHoldsOnlyTheRepositoriesItsAccessNames(t *testing.T) {
	t.Parallel()
	read := []domain.ForgeAction{domain.ForgeRead}
	thread := domain.Task{OwnsNoRepo: true, Repo: threadHome, Repos: []domain.TaskRepo{{Repo: threadHome, Actions: read}, {Repo: threadWeb, Actions: read}, {Repo: threadAPI}}}
	for repo, want := range map[domain.Repo]bool{threadWeb: true, threadAPI: false, threadHome: false, {Host: "github.com", Path: "oursky/other"}: false} {
		if got := thread.Holds(repo); got != want {
			t.Errorf("thread holds %s: %v, want %v", repo, got, want)
		}
	}
	own := domain.Task{Repo: threadHome, Repos: thread.Repos}
	if own.Holds(threadWeb) {
		t.Error("a task with a repository of its own holds another through this rule")
	}
}

// Every key of a repository's settings, as the settings reader takes them, is on the held row, so a key the settings gain
// is one a thread proposes with no second list to keep.
func TestTheHeldRowIsEveryKeyOfTheSettings(t *testing.T) {
	t.Parallel()
	var all []string
	for _, k := range domain.RepoSpecKeys() {
		all = append(all, k.Name)
	}
	if got := domain.ReachHeld.KeysRefusal(threadWeb, edits(all...)); got != "" {
		t.Errorf("an edit of every key %v: refused %q", all, got)
	}
}

// Each field of the settings is one key: a spec that differs from the zero one in that field alone changes that key and
// no other, so the keys a card and an answer name cover every field the settings gain.
func TestEachFieldOfTheSettingsChangesItsOneKey(t *testing.T) {
	t.Parallel()
	typ := reflect.TypeFor[domain.RepoSpec]()
	seen := map[string]bool{}
	for i := range typ.NumField() {
		var s domain.RepoSpec
		setSome(reflect.ValueOf(&s).Elem().Field(i))
		got := s.ChangedKeys(domain.RepoSpec{})
		if len(got) != 1 || seen[got[0]] {
			t.Errorf("field %s set: changed keys %v, want one key of its own", typ.Field(i).Name, got)
			continue
		}
		seen[got[0]] = true
	}
	if got := (domain.RepoSpec{}).ChangedKeys(domain.RepoSpec{}); len(got) != 0 {
		t.Errorf("no change: keys %v", got)
	}
}

// setSome makes v other than its zero value.
func setSome(v reflect.Value) {
	set := map[reflect.Kind]func(){
		reflect.Slice:  func() { v.Set(reflect.MakeSlice(v.Type(), 1, 1)) },
		reflect.String: func() { v.SetString("x") },
		reflect.Bool:   func() { v.SetBool(true) },
		reflect.Struct: func() { setSome(v.Field(0)) },
	}[v.Kind()]
	if set == nil {
		panic("setSome: no value for " + v.Kind().String())
	}
	set()
}

// The diff of a held repository's settings reads as one part per key it changes, in the settings' key order, each with
// every line of that key; a key it keeps is left out, and a line before any key is a part of its own.
func TestADiffReadsAsOnePartPerKeyItChanges(t *testing.T) {
	t.Parallel()
	same, add, del := domain.DiffSame, domain.DiffAdded, domain.DiffRemoved
	diff := []domain.DiffLine{
		{Kind: add, Text: "# moor"},
		{Kind: same, Text: "read:"},
		{Kind: add, Text: "  - github.com/o/lib"},
		{Kind: same, Text: "setup: make"},
		{Kind: del, Text: "hosts: [a.test]"},
		{Kind: add, Text: "hosts:"},
		{Kind: add, Text: "  - b.test"},
	}
	got := domain.DiffByKey(diff)
	want := []domain.KeyDiff{
		{Key: "", Diff: diff[:1]},
		{Key: "hosts", Diff: diff[4:]},
		{Key: "read", Diff: diff[1:3]},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parts %+v, want %+v", got, want)
	}
}
