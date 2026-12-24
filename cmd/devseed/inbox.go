package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// inboxScenes put what waits on mia in her Inbox: questions, a change to a saved task she watches, blocked requests and ended tasks.
var inboxScenes = []scene{
	{by: "mia", repo: "example-org/shop-api", prompt: "Write tests for the refund flow and fix what fails", ago: 20 * time.Minute, setUp: true, then: steps(
		asking("r1", "Should a partial refund give back the shipping fee? The refund tests disagree with the code: the policy page says the fee is kept, but two tests expect it back. I will change whichever side you say is wrong.", "Give it back", "Keep it"))},
	{by: "mia", repo: "example-org/docs-site", prompt: "Replace the outdated screenshots in the install guide", ago: 14 * time.Minute, setUp: true, then: steps(
		asking("p1", "Which plan name should the screenshots show, Shop or Shop Pro? The install guide says Shop, the app now says Shop Pro."))},
	{spec: "Dependency check", source: "run", by: "Ken", repo: "example-org/shop-api", ago: 12 * time.Minute, setUp: true, then: steps(proposingToSavedTask)},
	{by: "mia", repo: "example-org/shop-web", prompt: "Add a wishlist button to the product page and keep it after sign-in", ago: 17 * time.Minute, setUp: true, then: steps(blocked)},
	{spec: "Dependency check", source: "run", version: 1, by: "Ken", repo: "example-org/shop-api", ago: 40 * time.Minute, setUp: true, then: steps(refused("osv-mirror.example.net", "/v1/query"))},
	{spec: "Dependency check", source: "run", version: 1, by: "Ken", repo: "example-org/shop-api", ago: 35 * time.Minute, setUp: true, then: steps(refused("version.rustfs.com", "/latest.json"))},
	{spec: "Dependency check", source: "run", version: 1, by: "Ken", repo: "example-org/shop-api", ago: 30 * time.Minute, setUp: true, then: steps(refused("version.rustfs.com", "/latest.json"))},
	{spec: "Dependency check", source: "run", version: 1, by: "Ken", repo: "example-org/shop-api", ago: 25 * time.Minute, setUp: true, then: steps(refused("version.rustfs.com", "/latest.json"))},
	{spec: "Dependency check", source: "run", version: 1, by: "Ken", repo: "example-org/shop-api", ago: 8 * time.Minute, setUp: true, then: steps(refused("version.rustfs.com", "/latest.json"))},
	{by: "mia", repo: "example-org/docs-site", prompt: "Fix the broken links in the API reference", ago: 3 * time.Hour, setUp: true, then: steps(published("Opened draft pull request #61 and published a result page: 14 links fixed, 2 left for a person."))},
	{by: "mia", repo: "example-org/shop-web", prompt: "Check the cart and checkout flows after the date library upgrade", ago: 2 * time.Hour, setUp: true, then: steps(publishedReport("Eight of eleven flows passed.", cartReport))},
	{by: "mia", repo: "example-org/shop-web", prompt: "Upgrade the date library and check the order pages still render", ago: 90 * time.Minute, then: steps(failedIn("setup", "npm test failed: 3 tests in src/orders/date.test.ts expect the old week start"))},
}

// cartReport is a report whose case tables hold rows a person must see: two that look off and one that is blocked.
const cartReport = "# Cart and checkout\n\n## Cart\n\n| Case | Steps | Result |\n|---|---|---|\n" +
	"| `cart-total` | Open the cart | Pass |\n" +
	"| `cart-badge` | Add two items | Looks off<br>The badge covers the price |\n" +
	"| `cart-undo` | Remove an item | Looks off<br>Undo shows for one second |\n" +
	"| `cart-pay` | Pay with a card | Blocked<br>Needs a test card |\n\n## cart-pay\n\nA test card for the payment sandbox would unblock it.\n"

// publishedReport has the task publish a markdown report, so its case tables count and its Inbox row names the rows to see.
func publishedReport(line, report string) func(context.Context, *staged) error {
	return func(ctx context.Context, s *staged) error {
		s.wait(4 * time.Minute)
		return step{do: func(ctx context.Context, p *player) error {
			p.version++
			_, err := p.svc.Publish(ctx, p.id, task.PublishInput{Line: line, Summary: report, Report: true, EntryURL: p.resultURL, Digest: fmt.Sprintf("v%d-%s", p.version, p.id)})
			return wrap("publish", err)
		}}.do(ctx, s.player)
	}
}

// refused has the task's agent refused GET path on host, as a run of a saved task meets a host its spec does not list.
func refused(host, path string) func(context.Context, *staged) error {
	return func(ctx context.Context, s *staged) error {
		s.wait(time.Minute)
		h := domain.BlockedHit{Task: s.id, Proxy: domain.BoxProxy, Host: host, Port: 443, Method: "GET", Path: path, Reason: domain.DenyHost, Entry: domain.Suggest("GET", path, domain.Repo{}), At: s.clk.now}
		return wrap("blocked request", s.db.RecordBlocked(ctx, h))
	}
}

func asking(key, text string, options ...string) func(context.Context, *staged) error {
	return func(ctx context.Context, s *staged) error {
		s.wait(time.Minute)
		if err := keepLock(ctx, s.player); err != nil {
			return err
		}
		return ask(key, text, options...).do(ctx, s.player)
	}
}

const settingsProposalKey = "settings-1"

// settingsProposalNote is a title and a reason of two sentences.
const settingsProposalNote = "Limit the tracker to queries and open the files hosts\n" +
	"The tracker has no use for mutations. The nightly report links files kept on three hosts under example.com."

// savedTaskProposalNote is a title and a long reason, of about fourteen rows at the width of a phone.
const savedTaskProposalNote = "Let Dependency check reach pypi.org to look up Python advisories\n" +
	"The last four runs listed the Python packages of shop-api and could not look up one advisory for them, so the report said nothing about a third of what the repository installs.\n" +
	"Each of those runs asked for the same two requests, GET https://pypi.org/simple/ and GET https://pypi.org/pypi/example-package/json, and a person refused both while the task was waiting.\n" +
	"The change adds pypi.org with GET only, so a run reads advisories and can write nothing there. Nothing else in the saved task changes, and a run that never meets a Python package never reaches the host."

// seedSettingsProposal has a service token propose a change of the organisation settings, with no task: a line added to
// one rule and one rule added, over the newest version. Mia is the person the local portal signs in as, and she saves that
// version first, so she is among the people who saved the settings and her Inbox holds the proposal. It does nothing once the proposal is there.
func seedSettingsProposal(ctx context.Context, db *store.Store, now time.Time) error {
	asks, err := db.Asks(ctx, "")
	if err != nil || slices.ContainsFunc(asks, func(a domain.Ask) bool { return a.Key == settingsProposalKey }) {
		return wrap("settings proposal", err)
	}
	cur, err := db.LatestSettings(ctx)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return wrap("settings proposal", err)
	}
	v, err := db.SaveSettings(ctx, domain.SettingsWrite{Base: cur.N, Text: bigSettings, Note: "Let tasks read the staging shop", By: "Mia", At: now.Add(-time.Hour)})
	if err != nil {
		return wrap("settings proposal", err)
	}
	text := strings.Replace(v.Text, "    allow: [\"POST /graphql\"]\n", "    allow: [\"POST /graphql\"]\n    graphql_mutations: []\n", 1)
	text += "  files-host:\n    hosts: [files.example.com, cdn.example.com, uploads.example.com]\n    allow: [\"GET /**\"]\n"
	_, err = db.AddAsk(ctx, domain.Ask{
		Key: settingsProposalKey, Kind: domain.AskPropose, From: domain.ServicePerson("nightly"),
		Text: settingsProposalNote,
		Spec: &domain.SpecChange{File: domain.SettingsDoc, Base: v.N, Text: text},
	})
	return wrap("settings proposal", err)
}

// proposingToSavedTask has the agent propose one more host for the Dependency check saved task.
func proposingToSavedTask(ctx context.Context, s *staged) error {
	s.wait(time.Minute)
	if err := keepLock(ctx, s.player); err != nil {
		return err
	}
	a, err := asker(s.player)
	if err != nil {
		return err
	}
	text := strings.Replace(dependencyCheck, "    - registry.npmjs.org\n", "    - registry.npmjs.org\n    - pypi.org: [GET]\n", 1)
	_, err = a.AddAsk(ctx, domain.Ask{
		Task: s.id, Key: "s1", Kind: domain.AskPropose, Text: savedTaskProposalNote,
		Spec: &domain.SpecChange{File: domain.SavedSpecDir + "dependency-check.yaml", Base: 1, Text: text},
	})
	if err == nil {
		_, err = s.svc.Asked(ctx, s.id)
	}
	return wrap("propose", err)
}
