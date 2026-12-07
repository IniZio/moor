package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/a-h/templ"

	"github.com/IniZio/moor/internal/domain"
)

func renderText(t *testing.T, c templ.Component) string {
	t.Helper()
	var out strings.Builder
	if err := c.Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestWatchRowsListSavedTasksBeforeRepositoriesEachByName(t *testing.T) {
	rows := watchRows(domain.Watches{"repo:github.com/example-org/shop-web": true, "spec:pr-evidence": true, "repo:github.com/example-org/docs-site": true, "spec:audit": true})
	var names []string
	for _, r := range rows {
		names = append(names, r.What+" "+r.Name)
	}
	if want := "Saved task audit|Saved task pr-evidence|Repository example-org/docs-site|Repository example-org/shop-web"; strings.Join(names, "|") != want {
		t.Fatalf("rows %q, want %q", strings.Join(names, "|"), want)
	}
}

func TestTheWatchingPageHasAStopPerRowOneBrowserRowAndAnEmptyState(t *testing.T) {
	full := watchingView{Rows: watchRows(domain.Watches{"spec:pr-evidence": true}), Push: true}
	html := renderText(t, watchingScreen(full))
	for _, want := range []string{"Watching", "← Inbox", "also get every question, proposal, blocked request and end", ">Stop watching</button>", "pr-evidence", "Saved task", `id="push"`, "/static/notify.js", "Start watching from a saved task"} {
		if !strings.Contains(html, want) {
			t.Errorf("the page lacks %q:\n%s", want, html)
		}
	}
	empty := renderText(t, watchingScreen(watchingView{}))
	if !strings.Contains(empty, "You watch nothing.") || strings.Contains(empty, `id="push"`) || strings.Contains(empty, "Stop watching</button>") {
		t.Errorf("an empty page with no browser support should say so and hold no rows or browser row:\n%s", empty)
	}
}

func TestAWatchItemOffersTheOppositeOfWhatThePersonHas(t *testing.T) {
	repo, spec := watchPick{Scope: "repo:github.com/example-org/shop-web", Name: "example-org/shop-web"}, watchPick{Scope: "spec:audit", Name: "audit", On: true}
	if repo.label() != "Watch example-org/shop-web" || spec.label() != "Stop watching this saved task" {
		t.Fatalf("labels %q and %q", repo.label(), spec.label())
	}
	for _, tc := range []struct {
		p    watchPick
		want string
	}{{repo, `"level":"all"`}, {spec, `"level":"participating"`}} {
		if !strings.Contains(tc.p.vals("menu"), tc.want) {
			t.Errorf("%s sends %s, want %s", tc.p.label(), tc.p.vals("menu"), tc.want)
		}
	}
	menu := renderText(t, formMenu(repo))
	for _, want := range []string{`id="form-menu"`, `aria-haspopup="menu"`, ">Watch example-org/shop-web</button>", `hx-params="level,scope,label,view"`} {
		if !strings.Contains(menu, want) {
			t.Errorf("the form menu lacks %q:\n%s", want, menu)
		}
	}
}

func TestTheRunMenuHoldsWatchAlongsideSaveAsAndAgent(t *testing.T) {
	v := runView{Row: rowView{ID: "9"}, Facts: factsView{State: "Done", Harness: "claude"}, Watch: &watchPick{Scope: "repo:github.com/example-org/shop-web", Name: "example-org/shop-web"}}
	v.Actions = actionsView{Rerun: true, SaveAs: true}
	html := renderText(t, runHead(v))
	menu := html[strings.Index(html, `<details class="runmore"`):]
	save, watch, agent := strings.Index(menu, "Save as a task"), strings.Index(menu, ">Watch example-org/shop-web<"), strings.Index(menu, `id="rerun-agent"`)
	if save < 0 || watch < save || agent < watch {
		t.Errorf("the menu should read Save as a task, Watch, Agent:\n%s", menu)
	}
	v.Actions, v.Watch = actionsView{}, nil
	if strings.Contains(renderText(t, runHead(v)), "run-menu") {
		t.Error("a task that offers nothing and watches nothing still draws a menu")
	}
}

func withSight(s domain.Sight) context.Context {
	return context.WithValue(context.Background(), sightKey{}, s)
}

func blockedTask() domain.Task {
	return domain.Task{ID: "7", Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-api"}, StartedBy: "Mia", State: domain.Running}
}

func blockedItem(task domain.Task, reqs ...domain.BlockedRequest) domain.InboxItem {
	return domain.InboxItem{Kind: domain.InboxBlocked, Task: task, Blocked: reqs, Why: "You started this task"}
}

var blockedAt = time.Date(2026, 12, 7, 17, 29, 0, 0, time.UTC)

func refusedHost() domain.BlockedRequest {
	return domain.BlockedRequest{ID: 3, Task: "7", Proxy: domain.BoxProxy, Host: "registry.example.org", Port: 443, Method: "GET", Path: "/", Entry: "GET /", Reason: domain.DenyHost, Count: 3, LastAt: blockedAt}
}

func refusedAsk() domain.BlockedRequest {
	b := refusedHost()
	b.ID, b.Reason, b.Rule = 4, domain.DenyAsk, "staging"
	return b
}

func savedTask() domain.Task {
	t := blockedTask()
	t.Spec, t.SpecVersion = &domain.Spec{Name: "Dependency check", File: "tasks/dependency-check.yaml"}, 1
	return t
}

func choiceLabels(c inboxCard) string {
	var out []string
	for _, ch := range c.Choices {
		l := ch.Label
		if ch.Primary {
			l += "*"
		}
		out = append(out, l)
	}
	return strings.Join(out, "|")
}

func TestABlockedCardAsksOnceAndSaysWhereAndWhenItWasRefused(t *testing.T) {
	var c inboxCard
	task, other := savedTask(), savedTask()
	other.ID = "8"
	it := blockedItem(task, refusedHost(), refusedHost())
	it.Tasks, it.At = []domain.Task{task, other}, blockedAt
	fillBlocked(context.Background(), &c, it, blockedAt)
	if c.Head != "Allow registry.example.org?" || c.Body != "Refused in 2 tasks of Dependency check on shop-api, last just now: GET /" {
		t.Errorf("card says %q / %q", c.Head, c.Body)
	}
	if got := choiceLabels(c); got != "Dismiss|Allow for shop-api|Allow for Dependency check*" || c.BlockedID != "3" || c.Act != actBlocked {
		t.Errorf("choices %q on request %s, want Dismiss and both scopes, the saved task primary", got, c.BlockedID)
	}
}

func TestABlockedCardOffersTheChoicesEveryRequestAndTaskAllow(t *testing.T) {
	ended, fromHome := savedTask(), savedTask()
	ended.State, fromHome.SpecVersion = domain.Done, 0
	asked := blockedItem(savedTask(), refusedAsk())
	asked.Tasks = []domain.Task{savedTask(), blockedTask()}
	for _, tc := range []struct {
		name string
		it   domain.InboxItem
		want string
	}{
		{"a request an ask list holds", blockedItem(savedTask(), refusedAsk()), "Dismiss|Allow for this task*"},
		{"one an ask list holds in two tasks", asked, "Dismiss"},
		{"one an ask list holds in a task that ended", blockedItem(ended, refusedAsk()), "Dismiss"},
		{"a saved task's refused host", blockedItem(savedTask(), refusedHost()), "Dismiss|Allow for shop-api|Allow for Dependency check*"},
		{"a refused host beside an asked request", blockedItem(savedTask(), refusedHost(), refusedAsk()), "Dismiss"},
		{"a saved task read from the home", blockedItem(fromHome, refusedHost()), "Dismiss|Allow for shop-api*"},
	} {
		var c inboxCard
		fillBlocked(context.Background(), &c, tc.it, blockedAt)
		if got := choiceLabels(c); got != tc.want {
			t.Errorf("%s offers %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSomeoneWhoMayOnlyReadTheTaskGetsALinkAndNoAllowOnItsBlockedCard(t *testing.T) {
	task := savedTask()
	readOnly := domain.SightOf(domain.Reach{Repos: []domain.RepoAccess{{Repo: task.Repo}}, FetchedAt: blockedAt}, "GitHub", blockedAt)
	c := inboxCard{Open: "Open task", Href: "/tasks/7"}
	fillBlocked(withSight(readOnly), &c, blockedItem(task, refusedHost()), blockedAt)
	if len(c.Choices) != 0 || c.Act != actBlocked {
		t.Errorf("someone who may only read the task got %v", c.Choices)
	}
	if html := renderText(t, inboxItem(c)); strings.Contains(html, "hx-post") || !strings.Contains(html, ">Open task</a>") {
		t.Errorf("a read-only card should hold a link to the task and no action:\n%s", html)
	}
}

func TestACardNamesWhatBroughtItAndStopsItInPlace(t *testing.T) {
	c := inboxCard{Tag: "Blocked request", Class: "warn", Head: "Allow x?", Why: "You watch example-org/shop-api", Watch: domain.Watch{Scope: "repo:github.com/example-org/shop-api", Name: "example-org/shop-api"}, Act: actBlocked, TaskID: "7", BlockedID: "3", Choices: []blockedChoice{{Action: "dismiss", Label: "Dismiss"}, {Action: "allow_repo", Label: "Allow for shop-api", Primary: true}}}
	html := renderText(t, inboxItem(c))
	for _, want := range []string{"You watch example-org/shop-api", ">Stop watching example-org/shop-api</button>", `hx-put="/api/notify/levels"`, `hx-post="/inbox/tasks/7/blocked/3"`, `&#34;action&#34;:&#34;allow_repo&#34;`, "text-warn"} {
		if !strings.Contains(html, want) {
			t.Errorf("the card lacks %q:\n%s", want, html)
		}
	}
	c.Watch = domain.Watch{}
	if strings.Contains(renderText(t, inboxItem(c)), "Stop watching") {
		t.Error("a card that did not come from watching offers Stop watching")
	}
}
