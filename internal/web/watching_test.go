package web

import (
	"context"
	"slices"
	"strconv"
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
	for _, want := range []string{"Watching", `class="os-breadcrumb-link" href="/inbox">Inbox</a>`, "also get every question, proposal, blocked request and end", ">Stop watching</button>", "pr-evidence", "Saved task", `id="push"`, "/static/notify.js", "Start watching from a saved task"} {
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
	html := renderText(t, runEnd(v, false))
	menu := html[strings.Index(html, `id="run-menu"`):]
	save, watch, agent := strings.Index(menu, "Save as a task"), strings.Index(menu, ">Watch example-org/shop-web<"), strings.Index(menu, `commandfor="rerun"`)
	if save < 0 || watch < save || agent < watch {
		t.Errorf("the menu should read Save as a task, Watch, Agent:\n%s", menu)
	}
	v.Actions, v.Watch = actionsView{}, nil
	if strings.Contains(renderText(t, runEnd(v, false)), "run-menu") {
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

func labels(choices []blockedChoice) string {
	var out []string
	for _, ch := range choices {
		l := ch.Label
		if ch.Primary {
			l += "*"
		}
		out = append(out, l)
	}
	return strings.Join(out, "|")
}

func refusedAt(id domain.BlockedID, task domain.TaskID, host string, ago time.Duration) domain.BlockedRequest {
	b := refusedHost()
	b.ID, b.Task, b.Host, b.Path, b.LastAt = id, task, host, "/v1/query", blockedAt.Add(-ago)
	return b
}

func TestABlockedCardCountsItsRequestsAndListsEachHostOnceNewestFirst(t *testing.T) {
	task, other := savedTask(), savedTask()
	other.ID = "8"
	it := blockedItem(task, refusedAt(6, "7", "osv.example", 0), refusedHost(), refusedAt(5, "8", "registry.example.org", time.Minute))
	it.Tasks = []domain.Task{task, other}
	var c inboxCard
	fillBlocked(context.Background(), &c, it, nil)
	if c.Head != "Blocked requests" || c.kicker() != "" || c.BlockedID != "6" {
		t.Errorf("card %q under %q on request %s", c.Head, c.kicker(), c.BlockedID)
	}
	var rows []string
	for _, h := range c.Hosts {
		rows = append(rows, h.ID+" "+h.Name+" "+h.Request+" "+h.Tasks+": "+labels(h.Choices))
	}
	want := "6 osv.example GET /v1/query : Allow for Dependency check|Allow for shop-api, " +
		"3 registry.example.org GET / 2 tasks: Allow for Dependency check|Allow for shop-api"
	if got := strings.Join(rows, ", "); got != want {
		t.Errorf("rows = %q, want %q", got, want)
	}
	if got := labels(c.Choices); got != "Dismiss all|Allow all for shop-api|Allow all for Dependency check*" {
		t.Errorf("foot = %q", got)
	}
	free := inboxCard{Source: "Fix the broken links"}
	fillBlocked(context.Background(), &free, blockedItem(blockedTask(), refusedHost()), nil)
	if free.Head != "Blocked requests" || free.Source != "" || labels(free.Choices) != "Dismiss all|Allow all for shop-api|Allow all for this task*" {
		t.Errorf("a free task's card is %q from %q with %q, want the plain heading and the repository", free.Head, free.Source, labels(free.Choices))
	}
}

func TestEachHostOffersTheChoicesOneOfItsRequestsTakesAndTheFootEveryHosts(t *testing.T) {
	fromHome := savedTask()
	fromHome.SpecVersion = 0
	asked := blockedItem(savedTask(), refusedAsk())
	asked.Tasks = []domain.Task{savedTask(), blockedTask()}
	asked.Blocked = append(asked.Blocked, refusedAsk())
	asked.Blocked[1].ID, asked.Blocked[1].Task = 9, "8"
	for _, tc := range []struct {
		name      string
		it        domain.InboxItem
		row, foot string
	}{
		{"a request an ask list holds", blockedItem(savedTask(), refusedAsk()), "Allow for this task", "Dismiss all"},
		{"one an ask list holds in two tasks", asked, "", "Dismiss all"},
		{"a saved task's refused host", blockedItem(savedTask(), refusedHost()), "Allow for Dependency check|Allow for shop-api", "Dismiss all|Allow all for shop-api|Allow all for Dependency check*"},
		{"a refused host beside an asked request", blockedItem(savedTask(), refusedHost(), refusedAsk()), "Allow for this task|Allow for Dependency check|Allow for shop-api", "Dismiss all|Allow all for shop-api|Allow all for Dependency check*"},
		{"a saved task read from the home", blockedItem(fromHome, refusedHost()), "Allow for shop-api", "Dismiss all|Allow all for shop-api*"},
		{"a task with no saved task", blockedItem(blockedTask(), refusedHost()), "Allow for this task|Allow for shop-api", "Dismiss all|Allow all for shop-api|Allow all for this task*"},
		{"a task with no saved task beside an asked request", blockedItem(blockedTask(), refusedHost(), refusedAsk()), "Allow for this task|Allow for shop-api", "Dismiss all|Allow all for shop-api*"},
	} {
		var c inboxCard
		fillBlocked(context.Background(), &c, tc.it, nil)
		if len(c.Hosts) != 1 || labels(c.Hosts[0].Choices) != tc.row || labels(c.Choices) != tc.foot {
			t.Errorf("%s offers %+v and %q, want %q and %q", tc.name, c.Hosts, labels(c.Choices), tc.row, tc.foot)
		}
	}
}

func TestABlockedCardFoldsTheHostsPastSix(t *testing.T) {
	it := blockedItem(blockedTask())
	for i := range 8 {
		it.Blocked = append(it.Blocked, refusedAt(domain.BlockedID(i+10), "7", "h"+strconv.Itoa(i)+".example", time.Duration(i)*time.Minute))
	}
	c := inboxCard{TaskID: "7"}
	fillBlocked(context.Background(), &c, it, nil)
	if len(c.Hosts) != 6 || len(c.MoreHosts) != 2 || c.Hosts[0].Name != "h0.example" || c.MoreHosts[1].Name != "h7.example" {
		t.Fatalf("hosts %+v, more %+v; want the newest six, then two folded", c.Hosts, c.MoreHosts)
	}
	html := renderText(t, inboxItem(inboxDetail{inboxCard: c}))
	for _, want := range []string{">2 more hosts</summary>", ">h7.example<", `>Allow<svg class="os-icon" aria-hidden="true" data-glyph="chevron-down">`, "/inbox/tasks/7/blocked/17", "&#34;all&#34;:&#34;1&#34;"} {
		if !strings.Contains(html, want) {
			t.Errorf("the card lacks %q:\n%s", want, html)
		}
	}
}

func TestSomeoneWhoMayOnlyReadTheTaskGetsALinkAndNoAllowOnItsBlockedCard(t *testing.T) {
	task := savedTask()
	readOnly := domain.SightOf(domain.Reach{Repos: []domain.RepoAccess{{Repo: task.Repo}}, FetchedAt: blockedAt}, "GitHub", blockedAt)
	c := inboxCard{Open: "Open task", Href: "/tasks/7"}
	fillBlocked(withSight(readOnly), &c, blockedItem(task, refusedHost()), nil)
	if len(c.Choices) != 0 || len(c.Hosts) != 1 || len(c.Hosts[0].Choices) != 0 || c.Act != actBlocked {
		t.Errorf("someone who may only read the task got %v and %+v", c.Choices, c.Hosts)
	}
	if html := renderText(t, inboxItem(inboxDetail{inboxCard: c})); strings.Contains(html, "hx-post") || !strings.Contains(html, ">Open task</a>") || !strings.Contains(html, ">registry.example.org<") {
		t.Errorf("a read-only card should list the host, hold a link to the task and no action:\n%s", html)
	}
}

func TestACardNamesWhatBroughtItAndStopsItInPlace(t *testing.T) {
	c := inboxCard{Tag: "Blocked request", Class: "warn", Head: "Allow x?", Why: "You watch example-org/shop-api", Watch: domain.Watch{Scope: "repo:github.com/example-org/shop-api", Name: "example-org/shop-api"}, Act: actBlocked, TaskID: "7", BlockedID: "3", Choices: []blockedChoice{{Action: "dismiss", Label: "Dismiss"}, {Action: "allow_repo", Label: "Allow for shop-api", Primary: true}}}
	html := renderText(t, inboxItem(inboxDetail{inboxCard: c}))
	for _, want := range []string{"You watch example-org/shop-api", `aria-label="Stop watching example-org/shop-api (Shift S)"`, `hx-put="/api/notify/levels"`, `hx-post="/inbox/tasks/7/blocked/3"`, `&#34;action&#34;:&#34;allow_repo&#34;`} {
		if !strings.Contains(html, want) {
			t.Errorf("the card lacks %q:\n%s", want, html)
		}
	}
	c.Watch = domain.Watch{}
	if strings.Contains(renderText(t, inboxItem(inboxDetail{inboxCard: c})), "Stop watching") {
		t.Error("a card that did not come from watching offers Stop watching")
	}
}

func TestAHostOfATaskWithNoSavedTaskOffersOneThisTaskThatSaysWhatItReaches(t *testing.T) {
	for _, tc := range []struct {
		name   string
		it     domain.InboxItem
		action string
	}{
		{"a refused host", blockedItem(blockedTask(), refusedHost()), "allow_task_spec"},
		{"a refused host beside an asked request", blockedItem(blockedTask(), refusedHost(), refusedAsk()), "allow_task"},
	} {
		var c inboxCard
		fillBlocked(context.Background(), &c, tc.it, nil)
		var mine []blockedChoice
		for _, o := range c.Hosts[0].Choices {
			if o.Label == "Allow for this task" {
				mine = append(mine, o)
			}
		}
		if len(mine) != 1 || mine[0].Action != tc.action || mine[0].Says != grantSays(tc.action, c.Hosts[0].Name, takenBy(tc.it.Blocked, tc.action), blockedTask()) {
			t.Errorf("%s offers %+v, want one This task posting %s", tc.name, mine, tc.action)
		}
	}
}

func takenBy(rows []domain.BlockedRequest, action string) []domain.BlockedRequest {
	takes := domain.BlockedRequest.AllowsForTaskSpec
	if action == "allow_task" {
		takes = domain.BlockedRequest.AllowsForTask
	}
	return slices.DeleteFunc(slices.Clone(rows), func(b domain.BlockedRequest) bool { return !takes(b) })
}
