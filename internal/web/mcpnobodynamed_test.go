package web

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// nobodyNoLogin is the refusal of a proposal that reaches nobody when its reason writes no @ login, with the field that
// holds the reason.
func nobodyNoLogin(field string) string {
	return "nobody can decide this yet, name a person who decides in " + field + " with an @ before their login\n"
}

// nobodyWrongLogin is the refusal of a proposal that reaches nobody when its reason writes an @ login none of whom decides.
func nobodyWrongLogin(field string) string {
	return "nobody can decide this yet, no @ login in " + field + " matches a person who decides, name a person who decides in " + field + " with an @ before their login\n"
}

// proposalWithText is what a task's agent gives to propose the document of target as whole text, which holds a comment of
// its own.
func proposalWithText(target, why, comment string) map[string]any {
	text := "hosts: []\n# " + comment + "\n"
	if target == "settings" {
		text = settingsV33 + "# " + comment + "\n"
	}
	return map[string]any{"target": target, "why": why, "text": text}
}

func TestNobodyDecidesTheTaskIsToldAWrongLoginFromNoneForEachDocument(t *testing.T) {
	service := domain.ServicePerson("nightly")
	for _, target := range []string{"settings", "repo_spec", "task_spec"} {
		for name, c := range map[string]struct {
			known   []domain.Person
			why     string
			comment string
			want    string
		}{
			"a login nobody has":              {nil, "Open the shop\nAsk @ghost", "none", nobodyWrongLogin("why")},
			"a service the portal knows":      {[]domain.Person{service}, "Open the shop\nAsk @service:nightly", "none", nobodyWrongLogin("why")},
			"two logins":                      {nil, "Ask @ghost and @Bob", "none", nobodyWrongLogin("why")},
			"a login at the start":            {nil, "@ghost", "none", nobodyWrongLogin("why")},
			"a login only in the reason":      {nil, "Ask @ghost", "no login here", nobodyWrongLogin("why")},
			"a login only in the document":    {nil, "Open the shop", "ask @ghost", nobodyNoLogin("why")},
			"no login":                        {nil, "Open the shop", "none", nobodyNoLogin("why")},
			"mail in plain text is not a one": {nil, "Mail bob@example.com", "none", nobodyNoLogin("why")},
		} {
			a := newProposals()
			task := domain.Task{ID: "7", State: domain.Running, StartedBy: service}
			srv := proposePortalOf(t, a, task, knownNotify{known: c.known}, v33())
			text, isErr := callTool(t, srv, "propose", proposalWithText(target, c.why, c.comment))
			if !isErr || text != c.want || len(a.sent) != 0 {
				t.Errorf("%s, %s: error %v, got %q after %d proposals, want %q and none kept", target, name, isErr, text, len(a.sent), c.want)
			}
		}
	}
}

func TestNobodyDecidesThePersonsAgentIsToldAWrongLoginFromNoneInTheWordsOfNote(t *testing.T) {
	service := domain.ServicePerson("nightly")
	for _, target := range []string{"settings", "task_spec"} {
		for name, c := range map[string]struct {
			note    string
			comment string
			want    string
		}{
			"a service":                       {"Allow files\nAsk @service:nightly", "none", nobodyWrongLogin("note")},
			"a login nobody has":              {"Allow files\nAsk @ghost.", "none", nobodyWrongLogin("note")},
			"a login only in the note":        {"Allow files\nAsk @ghost", "no login here", nobodyWrongLogin("note")},
			"a login only in the document":    {"Allow files", "ask @ghost", nobodyNoLogin("note")},
			"no login":                        {"Allow files", "none", nobodyNoLogin("note")},
			"mail in plain text is not a one": {"Allow files\nMail bob@example.com", "none", nobodyNoLogin("note")},
		} {
			g := unsavedRig(anaPerson, service)
			args := proposalWithText(target, c.note, c.comment)
			args["note"] = c.note
			delete(args, "why")
			if target == "task_spec" {
				args["task"] = "project-map"
			}
			text, isErr := settingsCall(g, t, args)
			if !isErr || text != c.want || len(g.asks.list) != 0 {
				t.Errorf("%s, %s: error %v, got %q after %d asks, want %q and none kept", target, name, isErr, text, len(g.asks.list), c.want)
			}
		}
	}
}

func TestNobodyDecidesALoneAtNamesNobodyWhoseLoginWasNeverRead(t *testing.T) {
	service := domain.ServicePerson("nightly")
	for _, why := range []string{"Open the shop\nAsk @", "Open the shop\nAsk @ to decide"} {
		for _, target := range []string{"settings", "repo_spec", "task_spec"} {
			a := newSettingsAsks()
			task := domain.Task{ID: "7", State: domain.Running, StartedBy: service}
			srv := proposePortalOf(t, a, task, knownNotify{known: []domain.Person{anaPerson}}, v33())
			text, isErr := callTool(t, srv, "propose", proposalWithText(target, why, "none"))
			if !isErr || text != nobodyNoLogin("why") || len(a.sent) != 0 {
				t.Errorf("a task's agent, %s, %q: error %v, got %q after %d proposals, want %q and none kept", target, why, isErr, text, len(a.sent), nobodyNoLogin("why"))
			}
		}
		g := unsavedRig(anaPerson)
		args := map[string]any{"target": "settings", "note": why, "edits": filesEdit()}
		text, isErr := settingsCall(g, t, args)
		if !isErr || text != nobodyNoLogin("note") || len(g.asks.list) != 0 {
			t.Errorf("a person's agent, %q: error %v, got %q after %d asks, want %q and none kept", why, isErr, text, len(g.asks.list), nobodyNoLogin("note"))
		}
	}
}

func TestNobodyDecidesALoginThatContinuesWithADashDoesNotNameTheOneWhoDecides(t *testing.T) {
	task := domain.Task{ID: "7", State: domain.Running, StartedBy: domain.ServicePerson("nightly")}
	srv := proposePortalOf(t, newProposals(), task, knownNotify{known: []domain.Person{anaPerson}}, v33())
	text, isErr := callTool(t, srv, "propose", proposalWithText("settings", "Open the shop\nAsk @ana-", "none"))
	if !isErr || text != nobodyWrongLogin("why") || strings.Contains(text, "ana") {
		t.Errorf("a task's agent: error %v, %q, want %q and nothing it wrote", isErr, text, nobodyWrongLogin("why"))
	}
	g := unsavedRig(anaPerson)
	args := proposalWithText("settings", "Allow files\nAsk @ana-", "none")
	args["note"] = args["why"]
	delete(args, "why")
	text, isErr = settingsCall(g, t, args)
	if !isErr || text != nobodyWrongLogin("note") || strings.Contains(text, "ana") {
		t.Errorf("a person's agent: error %v, %q, want %q and nothing it wrote", isErr, text, nobodyWrongLogin("note"))
	}
}

func TestNobodyDecidesAProposalThatNamesAPersonWhoDecidesAndALoginNobodyHasIsKept(t *testing.T) {
	service := domain.ServicePerson("nightly")
	for _, target := range []string{"settings", "repo_spec", "task_spec"} {
		a := newSettingsAsks()
		task := domain.Task{ID: "7", State: domain.Running, StartedBy: service}
		srv := proposePortalOf(t, a, task, knownNotify{known: []domain.Person{anaPerson}}, v33())
		text, isErr := callTool(t, srv, "propose", proposalWithText(target, "Open the shop\nAsk @ghost or @github.com/ana", "none"))
		if isErr || !strings.HasPrefix(text, "Proposed a change to ") || len(a.sent) != 1 {
			t.Errorf("%s: error %v, %q after %d proposals, want a proposal kept", target, isErr, text, len(a.sent))
		}
	}
	g := unsavedRig(anaPerson)
	args := map[string]any{"target": "settings", "note": "Allow files\nAsk @ghost or @github.com/ana", "edits": filesEdit()}
	text, isErr := settingsCall(g, t, args)
	if isErr || !strings.HasPrefix(text, "Proposed a change to ") || len(g.asks.list) != 1 {
		t.Errorf("a person's agent: error %v, %q after %d asks, want a proposal kept", isErr, text, len(g.asks.list))
	}
}
