package main

import (
	"context"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// inboxScenes put what waits on mia in her Inbox: questions, a change to a saved task she watches, blocked requests and ended tasks.
var inboxScenes = []scene{
	{by: "mia", repo: "example-org/shop-api", prompt: "Write tests for the refund flow and fix what fails", ago: 20 * time.Minute, setUp: true, then: steps(
		asking("r1", "Should a partial refund give back the shipping fee? The refund tests disagree with the code: the policy page says the fee is kept, but two tests expect it back. I will change whichever side you say is wrong.", "Give it back", "Keep it"))},
	{by: "mia", repo: "example-org/docs-site", prompt: "Replace the outdated screenshots in the install guide", ago: 14 * time.Minute, setUp: true, then: steps(
		asking("p1", "Which plan name should the screenshots show, Shop or Shop Pro? The install guide says Shop, the app now says Shop Pro."))},
	{spec: "Dependency check", source: "run", by: "Ken", repo: "example-org/shop-api", ago: 12 * time.Minute, setUp: true, then: steps(proposingToSavedTask)},
	{by: "mia", repo: "example-org/shop-web", prompt: "Add a wishlist button to the product page and keep it after sign-in", ago: 17 * time.Minute, setUp: true, then: steps(blocked)},
	{by: "mia", repo: "example-org/docs-site", prompt: "Fix the broken links in the API reference", ago: 3 * time.Hour, setUp: true, then: steps(published("Opened draft pull request #61 and published a result page: 14 links fixed, 2 left for a person."))},
	{by: "mia", repo: "example-org/shop-web", prompt: "Upgrade the date library and check the order pages still render", ago: 90 * time.Minute, then: steps(failedIn("setup", "npm test failed: 3 tests in src/orders/date.test.ts expect the old week start"))},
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
		Task: s.id, Key: "s1", Kind: domain.AskPropose, Text: "Let Dependency check reach pypi.org to look up Python advisories",
		Spec: &domain.SpecChange{File: domain.SavedSpecDir + "dependency-check.yaml", Base: 1, Text: text},
	})
	if err == nil {
		_, err = s.svc.Asked(ctx, s.id)
	}
	return wrap("propose", err)
}
