package main

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/web"
)

// heldSettings is the settings of shop-web the thread edits: a setup line beside keys it may not touch, whose words the
// agent's read must never show.
const heldSettings = `setup: make setup
hosts:
  - api.example.com
secrets:
  deploy:
    hosts: [api.example.com]
    send: {basic_user: "ci"}
    allow: ["GET /v1/**"]
read:
  - github.com/example-org/shop-lib
`

// newSetupRig is a thread that linked shop-web through an applied link, so it holds read there, over settings that hold
// heldSettings and the thread's slack line.
func newSetupRig(t *testing.T) *linkRig {
	t.Helper()
	r := newLinkRig(t)
	r.saveSettings(t, shopWeb, heldSettings)
	ask := r.link(t, shopWeb, "Link shop-web")
	if _, err := r.ak.Answer(context.Background(), r.id, ask.ID, "Apply", "Mia", domain.Sight{}); err != nil {
		t.Fatal(err)
	}
	if len(r.holds(t, shopWeb)) != 1 {
		t.Fatalf("the thread holds %+v on shop-web after its link", r.holds(t, shopWeb))
	}
	return r
}

func setupEdits(value string, more ...map[string]any) []any {
	out := []any{map[string]any{"key": "setup", "value": value}}
	for _, m := range more {
		out = append(out, m)
	}
	return out
}

func (r *linkRig) proposeEdits(t *testing.T, name string, edits []any) (string, bool) {
	t.Helper()
	return r.propose(string(r.id), map[string]any{"why": "Change the setup\n\nThe build needs it.", "repository": name, "edits": edits})
}

// openOf is the open asks of the thread.
func (r *linkRig) openOf(t *testing.T) []domain.Ask {
	t.Helper()
	var open []domain.Ask
	for _, a := range r.stored(t) {
		if a.Open() {
			open = append(open, a)
		}
	}
	return open
}

// withoutLine is text with each line that starts with prefix left out.
func withoutLine(text, prefix string) string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if !strings.HasPrefix(l, prefix) {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// A thread that holds shop-web through its link proposes a new setup line by keyed edit: the change is that one line
// over the newest version, and Apply saves a version whose every other line is the one before it, byte for byte.
func TestAThreadChangesTheSetupLineOfARepositoryItHolds(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	ctx := context.Background()
	before := r.settingsOf(t, shopWeb)
	text, isErr := r.proposeEdits(t, "example-org/shop-web", setupEdits("make setup test"))
	open := r.openOf(t)
	if isErr || len(open) != 1 || !open[0].Spec.SetsUp() || open[0].Spec.Repo != shopWeb || open[0].Spec.Base != before.N {
		t.Fatalf("propose: error %v %q, open %+v, want one setup edit of shop-web over v%d", isErr, text, open, before.N)
	}
	ask := open[0]
	if want := strings.Replace(before.Text, "setup: make setup\n", "setup: make setup test\n", 1); ask.Spec.Text != want {
		t.Fatalf("proposed %q, want %q", ask.Spec.Text, want)
	}
	if !strings.Contains(text, "the settings of "+shopWeb.String()+" over v") || r.settingsOf(t, shopWeb).N != before.N {
		t.Errorf("the tool said %q, or the proposal saved a version", text)
	}
	t.Logf("the propose answers: %q", text)
	if _, err := r.ak.Answer(ctx, r.id, ask.ID, "Apply", "Mia", domain.Sight{}); err != nil {
		t.Fatal(err)
	}
	r.wantSetupSaved(t, ask, before)
}

// wantSetupSaved checks that Apply of ask saved the one version after before, whose every line but the setup line is
// before's, and typed the agent its sentence, with the thread's access as its link gave it.
func (r *linkRig) wantSetupSaved(t *testing.T, ask domain.Ask, before domain.SettingsVersion) {
	t.Helper()
	after, got := r.settingsOf(t, shopWeb), r.askNow(t, ask.ID)
	if after.N != before.N+1 || after.Text != ask.Spec.Text || withoutLine(after.Text, "setup:") != withoutLine(before.Text, "setup:") {
		t.Errorf("settings v%d %q, want v%d with the one line changed over %q", after.N, after.Text, before.N+1, before.Text)
	}
	if got.Answer != "Apply" || !strings.HasPrefix(got.Decision, "Applied: v") || !strings.Contains(got.Decision, "the settings of "+shopWeb.String()) || !got.Spec.SetsUp() {
		t.Errorf("ask %+v, want Apply with its decision typed and the setup reach kept", got)
	}
	t.Logf("the agent is typed: %q", got.Decision)
	if held := r.holds(t, shopWeb); len(held) != 1 {
		t.Errorf("the thread holds %+v on shop-web after the edit, want its link's access once", held)
	}
}

// The read form of the call answers with the setup line of the repository and none of the rest of its settings.
func TestTheReadOfASetupShowsTheSetupLineAndNothingElse(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	text, isErr := r.propose(string(r.id), map[string]any{"repository": "example-org/shop-web"})
	if isErr || !strings.Contains(text, "make setup") || !strings.Contains(text, shopWeb.String()) {
		t.Fatalf("read: error %v %q, want the setup line", isErr, text)
	}
	t.Logf("the read answers: %q", text)
	warn := web.ChannelReadsThis + "\n"
	if !strings.HasSuffix(text, warn) {
		t.Errorf("the read of the setup ends %q, want the channel warning %q", text, warn)
	}
	read := strings.TrimSuffix(text, warn)
	for _, word := range []string{"secrets", "deploy", "hosts", "api.example.com", "permissions", "forge", "shop-lib", "basic_user", "slack", bothChan} {
		if strings.Contains(read, word) {
			t.Errorf("the read of the setup shows %q: %q", word, text)
		}
	}
	if got := r.openOf(t); len(got) != 0 {
		t.Errorf("a read opened asks %+v", got)
	}
}

// A repository the thread does not hold is refused in one sentence that says nothing of whether it exists or has
// settings, for a read and for an edit alike: one moor does not know, one it knows with no settings, one with settings,
// one the thread holds by its start with no link, and a name that reads as none all give the same sentence.
func TestARepositoryTheThreadDoesNotHoldIsRefusedWithoutSayingWhatItIs(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	r.saveSettings(t, uiKit, "setup: make ui\n")
	before := r.settingsOf(t, uiKit)
	var told []string
	for _, name := range []string{"example-org/ui-kit", "example-org/shop-tools", "example-org/nope", "not a repository", "github.com/example-org/ui-kit/../shop-web", "example-org/shop-lib"} {
		told = append(told, r.refusedNotHeld(t, name, nil), r.refusedNotHeld(t, name, setupEdits("make evil")))
	}
	for _, s := range told[1:] {
		if s != told[0] {
			t.Errorf("the refusals differ beyond the name: %q and %q", told[0], s)
		}
	}
	for _, word := range []string{"install", "exist", "known", "unknown", "no settings", "App"} {
		if strings.Contains(told[0], word) {
			t.Errorf("the refusal %q says %q about the repository", told[0], word)
		}
	}
	if len(r.openOf(t)) != 0 || r.settingsOf(t, uiKit).N != before.N {
		t.Errorf("a refusal kept asks %+v or changed ui-kit", r.openOf(t))
	}
	t.Logf("the refusal: %q", told[0])
}

// refusedNotHeld calls propose for name with edits, or alone to read, and gives the refusal with the name masked, after
// checking it is the one sentence for a repository the thread does not hold.
func (r *linkRig) refusedNotHeld(t *testing.T, name string, edits []any) string {
	t.Helper()
	args := map[string]any{"repository": name}
	if edits != nil {
		args["why"], args["edits"] = "Change the setup", edits
	}
	text, isErr := r.propose(string(r.id), args)
	if !isErr || strings.TrimSpace(text) != domain.SetupNotHeld(name) {
		t.Errorf("%q with edits %v: error %v %q, want %q", name, edits != nil, isErr, text, domain.SetupNotHeld(name))
	}
	return strings.ReplaceAll(text, strconv.Quote(name), "NAME")
}

// An edit of any key besides setup, with it or alone, refuses the whole proposal in a sentence that names the key and
// says a person changes it on the repository's Settings page; nothing is kept and nothing saved.
func TestAnEditOfAnyOtherKeyRefusesTheWholeProposal(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	before := r.settingsOf(t, shopWeb)
	keys := []string{"hosts", "read", "secrets", "secrets.deploy.hosts", "prompts", "prompts.permissions.forge", "slack", "etc_hosts", "permissions", "Setup", "SETUP", "setup.hosts", "setup.", "setup..hosts", "hosts.setup", " setup", "setup ", "", "<<", "setup\nhosts"}
	for _, key := range keys {
		r.wantKeyRefused(t, key)
	}
	if len(r.openOf(t)) != 0 || r.settingsOf(t, shopWeb).N != before.N {
		t.Errorf("a refused proposal kept asks %+v or saved a version", r.openOf(t))
	}
	if text, isErr := r.propose(string(r.id), map[string]any{"why": "w", "repository": "example-org/shop-web", "text": "setup: make\n"}); !isErr || strings.TrimSpace(text) != domain.LinkAlone {
		t.Errorf("text with repository: error %v %q, want %q", isErr, text, domain.LinkAlone)
	}
	t.Logf("a refusal: %q", domain.ReachHeld.KeysRefusal(shopWeb, []domain.SpecEdit{{Key: "hosts"}}))
}

// wantKeyRefused checks that an edit of key, beside the setup edit, after it and alone, is refused whole.
func (r *linkRig) wantKeyRefused(t *testing.T, key string) {
	t.Helper()
	other := map[string]any{"key": key, "value": "[evil.test]"}
	for name, edits := range map[string][]any{"beside setup": setupEdits("make ok", other), "alone": {other}, "before setup": {other, setupEdits("make ok")[0]}} {
		text, isErr := r.proposeEdits(t, "example-org/shop-web", edits)
		want := domain.ReachHeld.KeysRefusal(shopWeb, []domain.SpecEdit{{Key: key}})
		if !isErr || strings.TrimSpace(text) != want || !strings.Contains(text, "Settings page") || !strings.Contains(text, strconv.Quote(key)) {
			t.Errorf("key %q %s: error %v %q, want %q", key, name, isErr, text, want)
		}
	}
}

// Whatever the value of the setup edit says, every key but the setup line is the one before it, byte for byte, in the
// settings saved after Apply: a value that is not one line is refused, a mapping, a list, an anchor and a merge key make
// no other key, and a value of one line changes only that line.
func TestNoValueOfASetupEditChangesAnotherKey(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	values := []string{
		"make test", "&anchor make test", "'hosts: [evil.test]'", "\"make\\nhosts: [evil.test]\"", "make\nhosts: [evil.test]", "|\n  make\n  hosts: [evil.test]\n",
		"{hosts: [evil.test]}", "[make, hosts]", "{<<: {hosts: [evil.test]}}", "*anchor", "!!map {hosts: [evil.test]}", "make # secrets: {}",
		"\"\"", "null", "~", "- make", "? hosts", "make: \n  hosts: [evil.test]", "\xef\xbb\xbfmake",
	}
	for _, value := range values {
		r.tryValue(t, value)
	}
}

// tryValue proposes a setup edit of value and applies it when it is kept, and checks that the saved settings differ from
// the ones before in the setup line alone.
func (r *linkRig) tryValue(t *testing.T, value string) {
	t.Helper()
	before := r.settingsOf(t, shopWeb)
	text, isErr := r.proposeEdits(t, "example-org/shop-web", setupEdits(value))
	open := r.openOf(t)
	if isErr {
		t.Logf("value %q refused: %s", value, strings.TrimSpace(text))
		if len(open) != 0 {
			t.Errorf("value %q: refused but kept %+v", value, open)
		}
		return
	}
	if len(open) != 1 {
		t.Fatalf("value %q: %q, open %+v", value, text, open)
	}
	for _, answer := range []string{"Apply", "Drop"} {
		r.answerWanting(t, open[0].ID, answer)
		if after := r.settingsOf(t, shopWeb); withoutLine(after.Text, "setup:") != withoutLine(before.Text, "setup:") || after.N > before.N+1 {
			t.Errorf("value %q saved v%d %q over v%d %q, want at most the setup line changed", value, after.N, after.Text, before.N, before.Text)
		}
	}
	t.Logf("value %q accepted: v%d, other lines unchanged", value, r.settingsOf(t, shopWeb).N)
}

// answerWanting answers ask as Mia, and fails the test for any error but a refusal.
func (r *linkRig) answerWanting(t *testing.T, ask int64, answer string) {
	t.Helper()
	if _, err := r.ak.Answer(context.Background(), r.id, ask, answer, "Mia", domain.Sight{}); err != nil && !errors.Is(err, domain.ErrRefused) {
		t.Fatal(err)
	}
}

// The ask a thread's setup edit keeps cannot be bent to change more at Apply: a text that changes another key is
// refused at the save, and nothing is saved.
func TestApplyRefusesAKeptSetupEditThatChangesAnotherKey(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	before := r.settingsOf(t, shopWeb)
	forged := &domain.SpecChange{Repo: shopWeb, Reach: domain.ReachHeld, Base: before.N, Text: strings.Replace(before.Text, "api.example.com", "evil.test", 1)}
	ask, err := r.store().AddAsk(context.Background(), domain.Ask{Task: r.id, Key: "forged", Kind: domain.AskPropose, Text: "Change the setup", Spec: forged})
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.ak.Answer(context.Background(), r.id, ask.ID, "Apply", "Mia", domain.Sight{})
	if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), domain.SetupMore(shopWeb)) || r.settingsOf(t, shopWeb).N != before.N {
		t.Errorf("Apply: %v, settings v%d, want refused with %q and nothing saved", err, r.settingsOf(t, shopWeb).N, domain.SetupMore(shopWeb))
	}
}

// A person whose sight does not reach shop-web cannot apply the setup edit, as the link refuses: nothing saved, the ask
// open for the next press.
func TestASetupEditIsRefusedToAPersonWhoseSightMissesTheRepository(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	before := r.settingsOf(t, shopWeb)
	r.proposeEdits(t, "example-org/shop-web", setupEdits("make test"))
	ask := r.openOf(t)[0]
	_, err := r.ak.Answer(context.Background(), r.id, ask.ID, "Apply", "Mia", toolsOnly())
	if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "shop-web is not among the repositories you reach") {
		t.Errorf("Apply: %v, want refused for sight", err)
	}
	if got := r.askNow(t, ask.ID); got.Answered || r.settingsOf(t, shopWeb).N != before.N {
		t.Errorf("ask %+v, settings v%d, want both unchanged", got, r.settingsOf(t, shopWeb).N)
	}
	if _, err := r.ak.Answer(context.Background(), r.id, ask.ID, "Apply", "Mia", domain.Sight{}); err != nil {
		t.Errorf("the next Apply: %v, want it decided", err)
	}
}

// The slack line is removed from shop-web's settings between the propose and the Apply: Apply refuses in one sentence
// and saves nothing, and a propose or a read after the removal is refused the same.
func TestASetupEditWhoseLinkWasRemovedIsRefusedAtApplyAndAtPropose(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	r.proposeEdits(t, "example-org/shop-web", setupEdits("make test"))
	ask := r.openOf(t)[0]
	r.saveSettings(t, shopWeb, withoutLine(r.settingsOf(t, shopWeb).Text, "slack:"))
	removed := r.settingsOf(t, shopWeb)
	_, err := r.ak.Answer(context.Background(), r.id, ask.ID, "Apply", "Mia", domain.Sight{})
	if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), domain.SetupUnlinked(shopWeb)) || strings.Contains(err.Error(), "\n") {
		t.Errorf("Apply: %v, want refused with %q", err, domain.SetupUnlinked(shopWeb))
	}
	if got := r.askNow(t, ask.ID); got.Answered || r.settingsOf(t, shopWeb).N != removed.N {
		t.Errorf("ask %+v, settings v%d, want the ask open and nothing saved", got, r.settingsOf(t, shopWeb).N)
	}
	notHeld := domain.SetupNotHeld("example-org/shop-web")
	text, isErr := r.proposeEdits(t, "example-org/shop-web", setupEdits("make again"))
	if !isErr || strings.TrimSpace(text) != notHeld {
		t.Errorf("propose after the removal: error %v %q, want %q", isErr, text, notHeld)
	}
	if text, isErr := r.propose(string(r.id), map[string]any{"repository": "example-org/shop-web"}); !isErr || strings.TrimSpace(text) != notHeld {
		t.Errorf("read after the removal: error %v %q, want %q", isErr, text, notHeld)
	}
}

// The settings moved on to a newer version between the propose and the Apply: Apply refuses it as stale in one
// sentence and saves nothing, as a link does.
func TestAStaleSetupEditIsRefusedAndSavesNothing(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	r.proposeEdits(t, "example-org/shop-web", setupEdits("make test"))
	ask := r.openOf(t)[0]
	r.saveSettings(t, shopWeb, strings.Replace(r.settingsOf(t, shopWeb).Text, "make setup", "make other", 1))
	newest := r.settingsOf(t, shopWeb)
	_, err := r.ak.Answer(context.Background(), r.id, ask.ID, "Apply", "Mia", domain.Sight{})
	if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), domain.SetupStale(shopWeb, newest.N)) || r.settingsOf(t, shopWeb).N != newest.N {
		t.Errorf("Apply: %v, settings v%d, want refused as stale at v%d with nothing saved", err, r.settingsOf(t, shopWeb).N, newest.N)
	}
}

// A task that owns a repository gets the old answers: repository with edits is refused as a link of one task's own, and
// its repo_spec edits of its own settings are proposed as before.
func TestATaskWithItsOwnRepositoryProposesAsBefore(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	r.startOwn("90")
	text, isErr := r.propose("90", map[string]any{"why": "w", "repository": "example-org/shop-web", "edits": setupEdits("make x")})
	if !isErr || strings.TrimSpace(text) != domain.LinkOwnRepo {
		t.Errorf("own repository with repository: error %v %q, want %q", isErr, text, domain.LinkOwnRepo)
	}
	text, isErr = r.propose("90", map[string]any{"why": "Set the build up", "target": "repo_spec", "edits": setupEdits("make x")})
	if isErr || !strings.Contains(text, "Proposed a change to this repository's settings over v") {
		t.Errorf("own repo_spec edit: error %v %q, want it proposed as before", isErr, text)
	}
}

// The same call twice is one ask.
func TestTheSameSetupEditTwiceIsOneAsk(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	for range 2 {
		if text, isErr := r.proposeEdits(t, "example-org/shop-web", setupEdits("make test")); isErr {
			t.Fatalf("propose: %q", text)
		}
	}
	if open := r.openOf(t); len(open) != 1 {
		t.Errorf("open asks %+v, want one", open)
	}
}
