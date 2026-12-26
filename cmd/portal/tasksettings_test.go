package main

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

// who is the person who signed in as the forge account of id, whom the fake forge names by its own host.
func (s *settingsRig) who(id string) domain.Person {
	s.t.Helper()
	people, err := s.store().KnownPeople(context.Background())
	if err != nil {
		s.t.Fatal(err)
	}
	for _, p := range people {
		if strings.HasSuffix(string(p), "/"+id) {
			return p
		}
	}
	s.t.Fatalf("nobody signed in as %s among %v", id, people)
	return ""
}

// taskProposes calls the task's propose tool as its agent does.
func (s *settingsRig) taskProposes(id string, args map[string]any) (string, bool) {
	s.t.Helper()
	return s.reachRig.propose(id, args)
}

// startsTask seeds a running task on shop-web that by started.
func (s *settingsRig) startsTask(id string, by domain.Person) {
	s.t.Helper()
	s.seed(on(seeded(id, 5, domain.Running, string(by)), shopWeb))
}

// startsEventTask seeds a running task on shop-web that an event started, which runs a saved task when saved says so.
func (s *settingsRig) startsEventTask(id string, saved bool) {
	s.t.Helper()
	t := on(seeded(id, 5, domain.Running, ""), shopWeb)
	if saved {
		t = fromSpec(t, "pr-evidence")
	} else {
		t.StartedBy = domain.EventStarterPrefix + "github"
	}
	s.seed(t)
}

func (s *settingsRig) asksOf(id string) []domain.Ask {
	s.t.Helper()
	list, err := s.store().Asks(context.Background(), domain.TaskID(id))
	if err != nil {
		s.t.Fatal(err)
	}
	return list
}

func taskArgs(more map[string]any) map[string]any {
	args := map[string]any{"target": "settings", "why": filesNote, "edits": ruleEdit("[]")}
	for k, v := range more {
		args[k] = v
		if v == nil {
			delete(args, k)
		}
	}
	return args
}

func taskAnswer(over, ask int) string {
	return "Proposed a change to the organisation settings over v" + strconv.Itoa(over) + ". A person applies or drops it on the task page; " +
		"the decision arrives as a message that starts \"moor answer to ask " + strconv.Itoa(ask) + ":\". End your turn to wait for it, or carry on with work that does not need it.\n"
}

func TestATaskProposesTheSettingsAndWaitsOnAnAskOverTheNewestVersionHoldingTheRenderedText(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.startsTask("31", s.who("3001"))
	if text, isErr := s.taskProposes("31", taskArgs(nil)); isErr || text != taskAnswer(2, 1) {
		t.Fatalf("error %v, %q, want %q", isErr, text, taskAnswer(2, 1))
	}
	got := s.asksOf("31")
	if len(got) != 1 {
		t.Fatalf("the task holds %d asks, want one", len(got))
	}
	a, v2 := got[0], s.current().Text
	if a.Task != "31" || a.Kind != domain.AskPropose || a.Text != filesNote || a.Spec == nil || a.Spec.File != domain.SettingsDoc || a.Spec.Base != 2 || a.From != "" || a.Branch != "" || a.Change != "" || !a.Expires.IsZero() {
		t.Errorf("the ask is %+v with spec %+v, want a proposal of the settings over v2 tied to the task, from no one and with no expiry", a, a.Spec)
	}
	if !strings.HasSuffix(a.Key, "@v2") || len(a.Key) != 16+len("@v2") {
		t.Errorf("the key is %q, want the hash of the call and @v2", a.Key)
	}
	if without := strings.Replace(a.Spec.Text, "    graphql_mutations: []\n", "", 1); without == a.Spec.Text || without != v2 || strings.Count(a.Spec.Text, "\n") != strings.Count(v2, "\n")+1 {
		t.Errorf("the kept text is\n%s\nwant v2 and the one added line", a.Spec.Text)
	}
	if st := s.loadTask("31").State; st != domain.Waiting {
		t.Errorf("the task is %s, want it waiting on the ask", st)
	}
	s.ana.call(get("", "/inbox")).has(t, http.StatusOK, waiting(1))
	s.ben.call(get("", "/inbox")).has(t, http.StatusOK, waiting(0))
}

func TestATextOfTheSettingsTypedWithOddSpacingByATaskIsKeptAsASaveRendersIt(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.startsTask("31", s.who("3001"))
	typed := strings.Replace(s.proposed, "hosts: [files.example.com]", "hosts:   [  files.example.com  ]", 1)
	if typed == s.proposed {
		t.Fatal("the typed text is the rendered one")
	}
	if text, isErr := s.taskProposes("31", taskArgs(map[string]any{"edits": nil, "text": typed})); isErr || text != taskAnswer(2, 1) {
		t.Fatalf("error %v, %q, want %q", isErr, text, taskAnswer(2, 1))
	}
	if got := s.asksOf("31"); len(got) != 1 || got[0].Spec.Text == typed || !strings.Contains(got[0].Spec.Text, "hosts: [files.example.com]") {
		t.Errorf("kept %+v, want the text as a save renders it, not as typed", got)
	}
}

func TestAProposalOfTheSettingsOfATaskNoPersonWhoDecidesStartedExpiresAndOneOfAStarterWhoDecidesDoesNot(t *testing.T) {
	t.Parallel()
	s := newSettingsRigWith(t, func(c *config) { c.askExpiry = time.Hour })
	s.startsTask("31", s.who("3001"))
	s.startsEventTask("32", true)
	for id, expires := range map[string]bool{"31": false, "32": true} {
		if text, isErr := s.taskProposes(id, taskArgs(map[string]any{"why": filesNote + "\n" + id})); isErr {
			t.Fatalf("task %s: refused: %s", id, text)
		}
		got := s.asksOf(id)
		if len(got) != 1 || got[0].Expires.IsZero() == expires {
			t.Errorf("task %s: asks %+v, want an expiry set = %v", id, got, expires)
		}
		if expires && (got[0].Expires.Before(time.Now().Add(50*time.Minute)) || got[0].Expires.After(time.Now().Add(70*time.Minute))) {
			t.Errorf("task %s expires at %v, want about an hour on", id, got[0].Expires)
		}
	}
}

func TestAProposalOfTheSettingsOfATaskReachesTheStarterWhoDecidesAndNotWhoDoesNot(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.startsTask("31", s.who("3001"))
	s.taskProposes("31", taskArgs(nil))
	s.ana.call(get("", "/inbox")).has(t, http.StatusOK, waiting(1), "Open the files host")
	s.ben.call(get("", "/inbox")).has(t, http.StatusOK, waiting(0))
}

func TestAProposalOfTheSettingsOfATaskOfASavedTaskThatAnEventStartedReachesThosePushOnItsRepository(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.startsEventTask("32", true)
	if text, isErr := s.taskProposes("32", taskArgs(nil)); isErr || text != taskAnswer(2, 1) {
		t.Fatalf("error %v, %q, want %q", isErr, text, taskAnswer(2, 1))
	}
	s.ana.call(get("", "/inbox")).has(t, http.StatusOK, waiting(1), "Open the files host")
	s.ben.call(get("", "/inbox")).has(t, http.StatusOK, waiting(0))
}

func TestAProposalOfTheSettingsThatNamesAPersonWhoDecidesReachesThemAndOneThatNamesAServiceIsRefusedForNobody(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.startsEventTask("32", false)
	s.startsEventTask("33", false)
	const nobody = "nobody can decide this yet, no @ login in why matches a person who decides, name a person who decides in why with an @ before their login\n"
	if text, isErr := s.taskProposes("32", taskArgs(map[string]any{"why": filesNote + "\nAsk @ben"})); isErr || text != taskAnswer(2, 1) {
		t.Fatalf("a named person: error %v, %q, want %q", isErr, text, taskAnswer(2, 1))
	}
	s.ben.call(get("", "/inbox")).has(t, http.StatusOK, waiting(1), "Open the files host")
	s.ana.call(get("", "/inbox")).has(t, http.StatusOK, waiting(0))
	if text, isErr := s.taskProposes("33", taskArgs(map[string]any{"why": filesNote + "\nAsk @service:nightly"})); !isErr || text != nobody {
		t.Errorf("a named service: error %v, %q, want %q", isErr, text, nobody)
	}
}

func TestAProposalOfTheSettingsThatNobodyWouldBeToldOfIsRefusedAndKeepsNothingAndTheTaskRuns(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.startsEventTask("32", false)
	const nobody = "nobody can decide this yet, name a person who decides in why with an @ before their login\n"
	if text, isErr := s.taskProposes("32", taskArgs(nil)); !isErr || text != nobody {
		t.Fatalf("error %v, %q, want %q", isErr, text, nobody)
	}
	if got := s.asksOf("32"); len(got) != 0 {
		t.Errorf("the refused call kept %+v", got)
	}
	if st := s.loadTask("32").State; st != domain.Running {
		t.Errorf("the task is %s, want it still running", st)
	}
}

func TestAProposalOfTheSettingsOfATaskIsRefusedInTheWordsOfTheChecksAndKeepsNothing(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.startsTask("31", s.who("3001"))
	secret := "credentials:\n  c:\n    value: sk-live-9f8e7d\nrules:\n  r:\n    hosts: [a.example]\n    credential: c\n    inject: {basic_user: x}\n    allow: \"*\"\n"
	hidden := s.current().Text + "# files host" + string(rune(0x202e)) + "\n"
	hiddenLine := 1 + strings.Count(hidden[:strings.IndexRune(hidden, rune(0x202e))], "\n")
	for name, c := range map[string]struct {
		args map[string]any
		want string
	}{
		"edits that do not apply":         {map[string]any{"edits": []map[string]any{{"key": "rules.shop-staging.hosts", "value": "[unclosed"}}}, "the edits do not apply: invalid file: edit \"rules.shop-staging.hosts\": the value is not valid YAML: invalid file: line 1: did not find expected ',' or ']'\n"},
		"a text a check refuses":          {map[string]any{"edits": nil, "text": "bogus: 1\n"}, "the organisation settings refuse the proposed text: line 1: unknown key \"bogus\" in the file, which has harness, session_days, experiments, held_out, protected_branches, preset_hosts, credentials, rules, allow, connections\n"},
		"a secret field":                  {map[string]any{"edits": nil, "text": secret}, "the organisation settings refuse the proposed text: line 3: " + yamlfile.SecretRefusal + "\n"},
		"a character that does not print": {map[string]any{"edits": nil, "text": hidden}, hiddenLineWords + strconv.Itoa(hiddenLine) + "\n"},
		"the same settings":               {map[string]any{"edits": nil, "text": s.current().Text}, "the proposed organisation settings are the same as v2\n"},
	} {
		text, isErr := s.taskProposes("31", taskArgs(c.args))
		if !isErr || text != c.want {
			t.Errorf("%s: error %v, got %q, want %q", name, isErr, text, c.want)
		}
	}
	if got := s.asksOf("31"); len(got) != 0 {
		t.Errorf("refused calls kept %d asks", len(got))
	}
	if st := s.loadTask("31").State; st != domain.Running {
		t.Errorf("the task is %s, want it still running", st)
	}
}

func TestAProposalOfTheSettingsOfATaskThatWaitsForItsStartedTasksIsRefusedAndKeepsNothing(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	waits := on(seeded("31", 5, domain.Waiting, string(s.who("3001"))), shopWeb)
	waits.Awaits = domain.AwaitsStarted
	s.seed(waits)
	text, isErr := s.taskProposes("31", taskArgs(nil))
	if !isErr || !strings.Contains(text, "end your turn") {
		t.Errorf("error %v, %q, want the refusal that tells the agent to end its turn", isErr, text)
	}
	if got := s.asksOf("31"); len(got) != 0 {
		t.Errorf("the refused call kept %+v", got)
	}
}

func TestOnlyTheTasksOwnTokenProposesTheSettingsAndAPortalWithNoSettingsRefusesInItsWords(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.startsTask("31", s.who("3001"))
	s.startsTask("32", s.who("3001"))
	other := toolCallWith("31", s.taskToken("32"), "propose", taskArgs(nil))
	s.do(other).has(t, http.StatusUnauthorized)
	if got := s.asksOf("31"); len(got) != 0 {
		t.Errorf("another task's token kept %+v", got)
	}
	ask := domain.Ask{Key: "k1", Kind: domain.AskPropose, Text: filesNote, Spec: &domain.SpecChange{File: domain.SettingsDoc, Text: s.proposed}}
	bare := asks{tokens: newTokens(s.key), db: s.store()}
	if _, err := bare.ProposeSettings(context.Background(), "31", s.taskToken("32"), ask); !errors.Is(err, domain.ErrBadToken) {
		t.Errorf("another task's token: %v, want a bad token", err)
	}
	_, err := bare.ProposeSettings(context.Background(), "31", s.taskToken("31"), ask)
	if !errors.Is(err, domain.ErrRefused) || err.Error() != "transition refused: "+domain.NoSettings {
		t.Errorf("a portal with no settings: %v, want the line that says it keeps none", err)
	}
	if got := s.asksOf("31"); len(got) != 0 {
		t.Errorf("a refused call kept %+v", got)
	}
}

func TestTheSameCallOfATaskIsTheSameAskWhileOpenAndAnswersHowItEndedAfterwards(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.startsTask("31", s.who("3001"))
	for i := range 2 {
		if text, isErr := s.taskProposes("31", taskArgs(nil)); isErr || text != taskAnswer(2, 1) {
			t.Fatalf("call %d: error %v, %q, want %q", i+1, isErr, text, taskAnswer(2, 1))
		}
	}
	if got := s.asksOf("31"); len(got) != 1 {
		t.Fatalf("the same call twice kept %d asks, want 1", len(got))
	}
	s.decideFor(s.ana, s.asksOf("31")[0], domain.DropAnswer).has(t, http.StatusOK, "Dropped.")
	want := "This change was proposed before as ask 1, which ended as Drop.\n"
	if text, isErr := s.taskProposes("31", taskArgs(nil)); isErr || text != want {
		t.Fatalf("after the Drop: error %v, %q, want %q", isErr, text, want)
	}
	if got := s.asksOf("31"); len(got) != 1 {
		t.Errorf("the call after the Drop kept %d asks, want still 1", len(got))
	}
}

func TestTheSameCallOfATaskOverNewerSettingsIsANewAskUnderANewKey(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.startsTask("31", s.who("3001"))
	s.taskProposes("31", taskArgs(nil))
	s.decideFor(s.ana, s.asksOf("31")[0], domain.DropAnswer).has(t, http.StatusOK, "Dropped.")
	moved := strings.Replace(s.current().Text, "api.example.com", "api.example.org", 1)
	s.ben.call(put("", 2, moved)).has(t, http.StatusOK, `"version":3`)
	if text, isErr := s.taskProposes("31", taskArgs(nil)); isErr || text != taskAnswer(3, 2) {
		t.Fatalf("over v3: error %v, %q, want %q", isErr, text, taskAnswer(3, 2))
	}
	if got := s.asksOf("31"); len(got) != 2 || got[1].Spec.Base != 3 || got[0].Key == got[1].Key || !strings.HasSuffix(got[1].Key, "@v3") {
		t.Errorf("kept %+v, want a second proposal over v3 under a second key", got)
	}
}

func TestTheReadOfTheSettingsByATaskIsTheNewestVersionAndKeepsNothing(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.startsTask("31", s.who("3001"))
	text, isErr := s.taskProposes("31", map[string]any{"target": "settings"})
	if want := "the organisation settings v2 follow. To change them, call propose again with target settings, why and edits, "; isErr || !strings.HasPrefix(text, want) || !strings.HasSuffix(text, "```yaml\n"+s.current().Text+"```\n") {
		t.Errorf("error %v, got\n%s\nwant it to start %q and hold v2", isErr, text, want)
	}
	if got := s.asksOf("31"); len(got) != 0 {
		t.Errorf("a read kept %+v", got)
	}
}

// measuredOf is a task of a Try, started by who, which runs under the settings stamp, empty for a lock with none, and
// has no lock at all when lock is false.
func (s *settingsRig) measuredOf(id string, who domain.Person, lock bool, stamp string) {
	s.t.Helper()
	t := on(measuredBy(id), shopWeb)
	t.StartedBy = who
	s.seed(t)
	if lock {
		if _, err := s.store().KeepLock(context.Background(), domain.TaskID(id), domain.Lock{Settings: stamp, RepoSpec: "v1 sha256:0a0a0a0a0a0a"}); err != nil {
			s.t.Fatal(err)
		}
	}
}

const filesRule = "{hosts: [files.example.com], allow: [\"GET /**\"]}"

// keptNothingElse fails unless the Try's proposal of the settings for task id made no ask, no version and no change to
// the task, and left one note.
func (s *settingsRig) keptNothingElse(id, title string) {
	s.t.Helper()
	if cur := s.current(); cur.Version != 2 {
		s.t.Errorf("the settings are v%d, want v2 and no new version", cur.Version)
	}
	if got := s.asksOf(id); len(got) != 0 {
		s.t.Errorf("asks %+v, want none: a Try's proposal is no ask", got)
	}
	if n := s.keptNotes(id, title); n != 1 {
		s.t.Errorf("%d notes say the Try kept the proposal, want one for the two calls", n)
	}
	if st := s.loadTask(id).State; st != domain.Running {
		s.t.Errorf("the task is %s, want it still running", st)
	}
}

func TestAProposalOfTheSettingsOfATaskATryMeasuresIsKeptApartOverTheVersionItStartedUnderAndMakesNoAsk(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.measuredOf("43", domain.ServicePerson("nightly"), true, "v1 sha256:0a0a0a0a0a0a")
	args := taskArgs(map[string]any{"edits": []map[string]any{{"key": "rules.files-host", "value": filesRule}}})
	for range 2 {
		if text, isErr := s.taskProposes("43", args); isErr || text != domain.KeptAnswer {
			t.Fatalf("error %v, %q, want the sentence of a kept proposal", isErr, text)
		}
	}
	got, err := s.store().KeptProposals(context.Background(), "43")
	if err != nil || len(got) != 1 || got[0].Spec == nil || got[0].Spec.File != domain.SettingsDoc || got[0].Spec.Base != 1 {
		t.Fatalf("kept %+v (%v), want one proposal of the settings over v1, which the task started under", got, err)
	}
	if text := got[0].Spec.Text; !strings.Contains(text, "files-host:") || strings.Contains(text, "shop-staging") {
		t.Errorf("the kept text is %q, want the edit applied to v1 and not to v2, which holds shop-staging", text)
	}
	s.keptNothingElse("43", "Open the files host")
}

func TestTheSameCallOfATaskATryMeasuresAfterAPersonSavedTheSettingsIsStillTheOneKeptProposalAndAnswersAsBefore(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.measuredOf("43", domain.ServicePerson("nightly"), true, "v1 sha256:0a0a0a0a0a0a")
	args := taskArgs(map[string]any{"edits": []map[string]any{{"key": "rules.files-host", "value": filesRule}}})
	first, isErr := s.taskProposes("43", args)
	if isErr || first != domain.KeptAnswer {
		t.Fatalf("error %v, %q, want the sentence of a kept proposal", isErr, first)
	}
	s.ana.call(put("", 2, s.proposed)).has(t, http.StatusOK, `"version":3`)
	if again, isErr := s.taskProposes("43", args); isErr || again != first {
		t.Fatalf("error %v, %q, want the answer of the first call, %q", isErr, again, first)
	}
	got, err := s.store().KeptProposals(context.Background(), "43")
	if err != nil || len(got) != 1 || got[0].Spec == nil || got[0].Spec.Base != 1 {
		t.Errorf("kept %+v (%v), want the one proposal over v1, which the task started under", got, err)
	}
}

func TestAProposalOfTheSettingsOfATaskATryMeasuresIsKeptOverTheNewestVersionWithNoLockAndOverVersionZeroWithNoStamp(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.measuredOf("43", domain.ServicePerson("nightly"), false, "")
	s.measuredOf("44", domain.ServicePerson("nightly"), true, "")
	for id, base := range map[string]int{"43": 2, "44": 0} {
		args := taskArgs(map[string]any{"edits": []map[string]any{{"key": "rules.files-host", "value": filesRule}}})
		if text, isErr := s.taskProposes(id, args); isErr || text != domain.KeptAnswer {
			t.Fatalf("task %s: error %v, %q, want the sentence of a kept proposal", id, isErr, text)
		}
		got, err := s.store().KeptProposals(context.Background(), domain.TaskID(id))
		if err != nil || len(got) != 1 || got[0].Spec == nil || got[0].Spec.Base != base {
			t.Errorf("task %s: kept %+v (%v), want one proposal over v%d", id, got, err, base)
		}
	}
	if got, _ := s.store().KeptProposals(context.Background(), "44"); len(got) == 1 && strings.Contains(got[0].Spec.Text, "shop-staging") {
		t.Errorf("over version 0 the kept text holds a rule of v2: %q", got[0].Spec.Text)
	}
}

func TestAProposalOfTheSettingsOfATaskATryMeasuresIsRefusedForAHiddenCharacterOnAnAddedLineAndKeepsNothing(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.measuredOf("43", domain.ServicePerson("nightly"), true, "v1 sha256:0a0a0a0a0a0a")
	v1, err := s.store().SettingsAt(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	hidden := v1.Text + "# files host" + string(rune(0x202e)) + "\n"
	line := 1 + strings.Count(hidden[:strings.IndexRune(hidden, rune(0x202e))], "\n")
	text, isErr := s.taskProposes("43", taskArgs(map[string]any{"edits": nil, "text": hidden}))
	if want := hiddenLineWords + strconv.Itoa(line) + "\n"; !isErr || text != want {
		t.Errorf("error %v, %q, want %q", isErr, text, want)
	}
	if got, err := s.store().KeptProposals(context.Background(), "43"); err != nil || len(got) != 0 {
		t.Errorf("kept %+v (%v), want no proposal", got, err)
	}
}
