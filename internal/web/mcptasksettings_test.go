package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

// settingsAsks keeps the proposals of the organisation settings that task 7's agent makes, as the portal does: each over
// v33, as ask 41, which endedAs says ended so when set.
type settingsAsks struct {
	*proposals
	endedAs string
}

func (a settingsAsks) ProposeSettings(_ context.Context, _ domain.TaskID, token string, in domain.Ask) (domain.Ask, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tokens, a.sent = append(a.tokens, token), append(a.sent, in)
	if a.err != nil {
		return domain.Ask{}, a.err
	}
	in.ID, in.Spec = 41, &domain.SpecChange{File: domain.SettingsDoc, Base: 33, Text: in.Spec.Text}
	if a.endedAs != "" {
		in.Answered, in.Answer = true, a.endedAs
	}
	return in, nil
}

// settingsPortal is the portal task 7's agent calls, whose organisation settings are v33 and whose Notify is notify.
func settingsPortal(t *testing.T, a Asks, started domain.Person, notify Notify, org SettingsService) *httptest.Server {
	t.Helper()
	return deadlineServer(t, proposePortalOf(t, a, domain.Task{ID: "7", State: domain.Running, StartedBy: started}, notify, org).Config.Handler)
}

func v33() SettingsService {
	return orgSettings{newest: domain.SettingsVersion{N: 33, Text: settingsV33}, savers: []domain.Person{miaPerson}}
}

func newSettingsAsks() settingsAsks { return settingsAsks{proposals: newProposals()} }

const taskAnswer = "Proposed a change to the organisation settings over v33. A person applies or drops it on the task page; the decision arrives as a message that starts \"moor answer to ask 41:\". End your turn to wait for it, or carry on with work that does not need it.\n"

func TestAnOrganisationSettingsProposalNamesNoCard(t *testing.T) {
	srv := settingsPortal(t, newSettingsAsks(), miaPerson, knownNotify{}, v33())
	edits := []map[string]any{{"key": "rules.shop.graphql_mutations", "value": "[]"}}
	text, isErr := callTool(t, srv, "propose", map[string]any{"target": "settings", "why": "Open the shop", "edits": edits})
	if isErr || strings.Contains(text, "card") || strings.Contains(text, "Slack") {
		t.Fatalf("error %v, the answer names a card the settings are never decided on: %q", isErr, text)
	}
}

func TestTheTaskProposesTheOrganisationSettingsByEditsAndByTextAndTheAnswerHasTheHeadOfTheDecision(t *testing.T) {
	a := newSettingsAsks()
	srv := settingsPortal(t, a, miaPerson, knownNotify{}, v33())
	edits := []map[string]any{{"key": "rules.shop.graphql_mutations", "value": "[]"}}
	if text, isErr := callTool(t, srv, "propose", map[string]any{"target": "settings", "why": "Open the shop\nThe report needs it", "edits": edits}); isErr || text != taskAnswer {
		t.Fatalf("by edits: error %v, %q, want %q", isErr, text, taskAnswer)
	}
	typed := settingsV33 + "    graphql_mutations: []\n"
	if text, isErr := callTool(t, srv, "propose", map[string]any{"target": "settings", "why": "Open the shop", "text": typed}); isErr || text != taskAnswer {
		t.Fatalf("by text: error %v, %q, want %q", isErr, text, taskAnswer)
	}
	if len(a.sent) != 2 || a.tokens[0] != "task.seven" {
		t.Fatalf("the portal was asked %d times with tokens %q, want twice with the task's own", len(a.sent), a.tokens)
	}
	first, second := a.sent[0], a.sent[1]
	if first.Kind != domain.AskPropose || first.Text != "Open the shop\nThe report needs it" || first.Spec == nil || first.Spec.File != domain.SettingsDoc || first.Spec.Text != "" ||
		len(first.SpecEdits) != 1 || first.SpecEdits[0] != (domain.SpecEdit{Key: "rules.shop.graphql_mutations", Value: "[]"}) || len(first.Key) != 16 {
		t.Errorf("by edits the portal got %+v with edits %+v, want a proposal of the settings holding the edit and a key of the call", first, first.SpecEdits)
	}
	if second.Spec == nil || second.Spec.File != domain.SettingsDoc || second.Spec.Text != typed || len(second.SpecEdits) != 0 || second.Key == first.Key {
		t.Errorf("by text the portal got %+v with edits %+v, want the typed text and no edit under a key of its own", second, second.SpecEdits)
	}
}

func TestTheTaskReadsTheOrganisationSettingsWithTheTargetAndNoChangeInTheWordsOfWhy(t *testing.T) {
	a := newSettingsAsks()
	want := "the organisation settings v33 follow. To change them, call propose again with target settings, why and edits, each a key and its whole new value as YAML, " +
		"such as edits: [{\"key\": \"rules.example.hosts\", \"value\": \"[api.example.com]\"}]. Give text only to rewrite the whole document.\n" +
		"```yaml\n" + settingsV33 + "```\n"
	for name, notify := range map[string]Notify{"no notifier": nil, "a notifier that tells nobody": knownNotify{}} {
		srv := settingsPortal(t, a, domain.ServicePerson("nightly"), notify, v33())
		if text, isErr := callTool(t, srv, "propose", map[string]any{"target": "settings"}); isErr || text != want {
			t.Errorf("%s: error %v, got\n%s\nwant\n%s", name, isErr, text, want)
		}
	}
	if len(a.sent) != 0 {
		t.Errorf("a read asked the portal to keep %d proposals", len(a.sent))
	}
	bare := settingsPortal(t, a, miaPerson, knownNotify{}, nil)
	if text, isErr := callTool(t, bare, "propose", map[string]any{"target": "settings"}); !isErr || text != "this portal keeps no organisation settings\n" {
		t.Errorf("a portal with no settings: error %v, %q", isErr, text)
	}
}

func TestTheTaskIsRefusedTheCallsThatAreNoWholeProposalOfTheSettingsInTheWordsOfToday(t *testing.T) {
	edit := []map[string]any{{"key": "rules.shop.graphql_mutations", "value": "[]"}}
	for name, c := range map[string]struct {
		args map[string]any
		want string
	}{
		"files":           {map[string]any{"why": "w", "files": noteFiles[:1]}, "give one target: home with files, or repo_spec, task_spec or settings with edits or text\n"},
		"files and edits": {map[string]any{"why": "w", "files": noteFiles[:1], "edits": edit}, "give one target: home with files, or repo_spec, task_spec or settings with edits or text\n"},
		"edits and text":  {map[string]any{"why": "w", "edits": edit, "text": settingsV33}, "give edits or text, not both: edits change some keys, text is the whole document\n"},
		"no why":          {map[string]any{"edits": edit}, "a proposal needs its why: the title line, then the reason\n"},
		"a blank why":     {map[string]any{"why": " \n", "edits": edit}, "a proposal needs its why: the title line, then the reason\n"},
		"over 1 MiB":      {map[string]any{"why": "w", "text": strings.Repeat("x", maxProposal)}, "a proposal holds at most 1 MiB, and this one holds more\n"},
	} {
		a := newSettingsAsks()
		args := map[string]any{"target": "settings"}
		for k, v := range c.args {
			args[k] = v
		}
		text, isErr := callTool(t, settingsPortal(t, a, miaPerson, knownNotify{}, v33()), "propose", args)
		if !isErr || text != c.want || len(a.sent) != 0 {
			t.Errorf("%s: error %v, got %q after %d proposals, want %q and none kept", name, isErr, text, len(a.sent), c.want)
		}
	}
}

func TestTheTaskIsRefusedAProposalOfTheSettingsThatNobodyWouldBeToldOfUnlessAPersonWhoDecidesIsNamedOrATryMeasuresIt(t *testing.T) {
	const nobody = "nobody can decide this yet, name a person who decides in why with an @ before their login\n"
	edit := []map[string]any{{"key": "rules.shop.graphql_mutations", "value": "[]"}}
	service := domain.ServicePerson("nightly")
	cases := []struct {
		name    string
		started domain.Person
		measure bool
		notify  Notify
		why     string
		want    string
	}{
		{"a starter who decides", miaPerson, false, knownNotify{}, "Open the shop", taskAnswer},
		{"a service started it", service, false, knownNotify{}, "Open the shop", nobody},
		{"a service started it and it names a person who decides", service, false, knownNotify{known: []domain.Person{anaPerson}}, "Open the shop\nAsk @github.com/ana", taskAnswer},
		{"a service started it and it names a service", service, false, knownNotify{known: []domain.Person{service}}, "Open the shop\nAsk @service:nightly", nobodyWrongLogin("why")},
		{"no notifier", miaPerson, false, nil, "Open the shop", nobody},
		{"a Try measures it with no notifier", service, true, nil, "Open the shop", taskAnswer},
		{"a Try measures it and nobody would be told", service, true, knownNotify{}, "Open the shop", taskAnswer},
	}
	for _, c := range cases {
		a := newSettingsAsks()
		task := domain.Task{ID: "7", State: domain.Running, StartedBy: c.started}
		if c.measure {
			task.ArmRun = "t1"
		}
		text, _ := callTool(t, proposePortalOf(t, a, task, c.notify, v33()), "propose", map[string]any{"target": "settings", "why": c.why, "edits": edit})
		if text != c.want || (len(a.sent) == 1) != (c.want == taskAnswer) {
			t.Errorf("%s: got %q after %d proposals, want %q", c.name, text, len(a.sent), c.want)
		}
	}
}

func TestTheTaskIsAnsweredWithTheNumberAndTheEndOfAProposalThatEndedWhenTheSameCallComesAgain(t *testing.T) {
	edit := []map[string]any{{"key": "rules.shop.graphql_mutations", "value": "[]"}}
	for _, ended := range []string{domain.ApplyAnswer, domain.DropAnswer, domain.StaleAnswer} {
		a := newSettingsAsks()
		a.endedAs = ended
		srv := settingsPortal(t, a, miaPerson, knownNotify{}, v33())
		want := "This change was proposed before as ask 41, which ended as " + ended + ".\n"
		if text, isErr := callTool(t, srv, "propose", map[string]any{"target": "settings", "why": "w", "edits": edit}); isErr || text != want {
			t.Errorf("ended as %s: error %v, %q, want %q", ended, isErr, text, want)
		}
	}
}

// docTargets are the documents of a task other than the settings, by the head of the answer to a proposal of each.
var docTargets = map[string]string{
	"repo_spec": "Proposed a change to this repository's settings over v3. ",
	"task_spec": "Proposed a change to this task's stored prompt over v2. ",
}

func TestTheTaskHoldsTheRepositorySpecAndItsOwnSpecToTheRulesOfTheSettingsRefusedForNobodyAndAnsweredAsEndedOnceTheAskEnded(t *testing.T) {
	for target, head := range docTargets {
		checkWhoIsToldOf(t, target, head)
		checkAnEndedAsk(t, target, head)
	}
}

// checkWhoIsToldOf calls the tool for target by tasks whose starters and notifiers differ, and wants the answer head only
// where somebody who decides would be told, or a Try measures the task.
func checkWhoIsToldOf(t *testing.T, target, head string) {
	t.Helper()
	const nobody = "nobody can decide this yet, name a person who decides in why with an @ before their login\n"
	service := domain.ServicePerson("nightly")
	for name, c := range map[string]struct {
		started domain.Person
		measure bool
		notify  Notify
		why     string
		want    string
	}{
		"no notifier":                    {miaPerson, false, nil, "w", nobody},
		"a service started it":           {service, false, knownNotify{}, "w", nobody},
		"it names a service":             {service, false, knownNotify{known: []domain.Person{service}}, "w\nAsk @service:nightly", nobodyWrongLogin("why")},
		"a Try measures it, no notifier": {service, true, nil, "w", head},
		"a Try measures it, nobody told": {service, true, knownNotify{}, "w", head},
		"a starter who decides":          {miaPerson, false, knownNotify{}, "w", head},
		"it names a person who decides":  {service, false, knownNotify{known: []domain.Person{anaPerson}}, "w\nAsk @github.com/ana", head},
	} {
		a := newProposals()
		task := domain.Task{ID: "7", State: domain.Running, StartedBy: c.started}
		if c.measure {
			task.ArmRun = "t1"
		}
		args := map[string]any{"target": target, "why": c.why, "text": "hosts: []\n"}
		text, _ := callTool(t, proposePortalOf(t, a, task, c.notify, v33()), "propose", args)
		if !strings.HasPrefix(text, c.want) || (len(a.sent) == 1) != (c.want == head) {
			t.Errorf("%s, %s: got %q after %d proposals, want it to start %q", target, name, text, len(a.sent), c.want)
		}
	}
}

// checkAnEndedAsk makes the proposal for target, ends its ask each way, and wants the call repeated to name how it ended.
func checkAnEndedAsk(t *testing.T, target, head string) {
	t.Helper()
	a := newProposals()
	srv := proposePortalOf(t, a, domain.Task{ID: "7", State: domain.Running, StartedBy: miaPerson}, knownNotify{}, v33())
	args := map[string]any{"target": target, "why": "w", "text": "hosts: []\n"}
	if text, isErr := callTool(t, srv, "propose", args); isErr || !strings.HasPrefix(text, head) {
		t.Fatalf("%s: error %v, %q, want it to start %q", target, isErr, text, head)
	}
	for _, ended := range []string{domain.ApplyAnswer, domain.DropAnswer, domain.StaleAnswer} {
		ask := a.byKey[a.sent[len(a.sent)-1].Key]
		ask.Answered, ask.Answer = true, ended
		a.byKey[ask.Key] = ask
		want := "This change was proposed before as ask 1, which ended as " + ended + ".\n"
		if again, isErr := callTool(t, srv, "propose", args); isErr || again != want {
			t.Errorf("%s again after %s: error %v, %q, want %q", target, ended, isErr, again, want)
		}
	}
}

func TestTheSizeAndEndedLinesAreTheSameFromBothScopesAndTheNobodyLineDiffersInTheNameOfTheReasonField(t *testing.T) {
	g := unsavedRig()
	person := func(args map[string]any) string {
		text, isErr := settingsCall(g, t, args)
		if !isErr {
			t.Fatalf("the person tool answered %q", text)
		}
		return text
	}
	big := person(settingsArgs(map[string]any{"edits": nil, "text": strings.Repeat("x", maxProposal)}))
	a := newSettingsAsks()
	task := func(args map[string]any) string {
		text, isErr := callTool(t, settingsPortal(t, a, domain.ServicePerson("nightly"), knownNotify{}, v33()), "propose", args)
		if !isErr {
			t.Fatalf("the task tool answered %q", text)
		}
		return text
	}
	if got := task(map[string]any{"target": "settings", "why": "w", "text": strings.Repeat("x", maxProposal)}); got != big {
		t.Errorf("the size line is %q from the task and %q from the person", got, big)
	}
	nobody := person(settingsArgs(nil))
	if got := task(map[string]any{"target": "settings", "why": "w", "edits": filesEdit()}); strings.Replace(nobody, "in note", "in why", 1) != got || nobody == got {
		t.Errorf("the nobody line is %q from the task and %q from the person, want them to differ in the field's name alone", got, nobody)
	}
}

func TestOnlyTheTasksOwnTokenReadsOrProposesTheSettings(t *testing.T) {
	a := newSettingsAsks()
	srv := settingsPortal(t, a, miaPerson, knownNotify{}, v33())
	for name, call := range map[string]string{
		"a read":     `"propose","arguments":{"target":"settings"}`,
		"a proposal": `"propose","arguments":{"target":"settings","why":"w","text":"rules: {}\n"}`,
	} {
		for who, token := range map[string]string{"no token": "", "another task's token": "task.eight"} {
			if code := rawCall(t, srv, token, call); code != http.StatusUnauthorized {
				t.Errorf("%s with %s: status %d, want 401", name, who, code)
			}
		}
	}
	if len(a.sent) != 0 {
		t.Errorf("a proposal was kept without the task's token: %v", a.sent)
	}
}

// proposeTool is the task's propose tool as the agent lists it.
func proposeTool(t *testing.T, srv *httptest.Server) *mcp.Tool {
	t.Helper()
	cs, err := desk(t, srv, "task.seven", nil)
	if err != nil {
		t.Fatal(err)
	}
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Name == "propose" {
			return tool
		}
	}
	t.Fatal("the task's tools have no propose")
	return nil
}

func TestTheToolNamesTheSettingsAsATargetInItsDescriptionAndItsSchema(t *testing.T) {
	tool := proposeTool(t, settingsPortal(t, newSettingsAsks(), miaPerson, knownNotify{}, v33()))
	b, _ := json.Marshal(tool.InputSchema)
	var schema struct {
		Properties map[string]struct{ Description string }
	}
	if err := json.Unmarshal(b, &schema); err != nil {
		t.Fatal(err)
	}
	for field, want := range map[string]string{"target": "settings (the organisation settings)", "text": "for repo_spec, task_spec, settings or box", "edits": "for repo_spec, task_spec, settings or box"} {
		if got := schema.Properties[field].Description; !strings.Contains(got, want) {
			t.Errorf("the schema describes %s as %q, want it to hold %q", field, got, want)
		}
	}
	for _, want := range []string{"or settings (the organisation settings): change keys with edits", "target settings with no change to read the organisation settings"} {
		if !strings.Contains(tool.Description, want) {
			t.Errorf("the description lacks %q: %s", want, tool.Description)
		}
	}
}
