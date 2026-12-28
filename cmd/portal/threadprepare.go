package main

import (
	"context"
	"log/slog"
	"net/url"
	"strings"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/warm"
	"github.com/IniZio/moor/internal/web"
)

// queueBuild queues a build of repo for by, marking each Prepare task it starts with the thread task asked.
type queueBuild func(ctx context.Context, repo domain.Repo, by domain.Person, asked domain.TaskID) (domain.BuildQueued, error)

// building gives a the warm service's build, which an Apply of a thread's setup line queues the repository's Prepare through.
func (a asks) building(build queueBuild) asks {
	a.build = build
	return a
}

// preparing queues the Prepare of repo for t's thread as the Prepare now button does for by, who sees with sight: the same
// function, the same sight check and the same refusals. It is the sentence that says whether preparing started, led by a
// space, and empty when this portal queues none. A Prepare that cannot be queued never fails the Apply, whose setup line is saved.
func (a asks) preparing(ctx context.Context, t domain.Task, repo domain.Repo, by domain.Person, sight domain.Sight) string {
	if a.build == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, promptsWithin)
	defer cancel()
	q, why, _, err := web.PrepareNow(ctx, func(ctx context.Context, repo domain.Repo, by domain.Person) (domain.BuildQueued, error) {
		return a.build(ctx, repo, by, t.ID)
	}, repo, by, sight)
	switch {
	case why != "":
		return " Preparing did not start: " + why
	case err != nil:
		slog.WarnContext(ctx, "an Apply's Prepare was not queued", "task", t.ID, "repo", repo, "err", err)
		return " Preparing did not start: moor could not queue it, so use Prepare now on the repository's page."
	}
	return " " + web.BuiltText(q)
}

// prepareEnds tells a thread how the Prepare its Apply queued ended.
type prepareEnds struct {
	db *store.Store
	// deliver types the answer of an ask to its agent, as the run page's answer route does.
	deliver   func(context.Context, domain.Ask, domain.Person) (domain.Ask, error)
	publicURL string
}

// ended types the thread task that asked for the Prepare t one line, once: how it ended, as the Repositories page words it,
// with the Prepare task's page. The line goes through an ask of the thread stored answered in one write, so it is never
// open to the Inbox or a notice, and it reaches the agent as an answer does and wakes the thread. The ask's key names the
// Prepare task, so a second report of the same end finds the first, typed already, and types nothing. A Prepare no thread
// asked for tells nobody.
func (p prepareEnds) ended(ctx context.Context, t domain.Task, row domain.WarmRow) {
	if t.Prepare == nil || t.Prepare.Asked == "" {
		return
	}
	asked := t.Prepare.Asked
	link := ""
	if p.publicURL != "" {
		link = strings.TrimRight(p.publicURL, "/") + "/tasks/" + url.PathEscape(string(t.ID))
	}
	line := domain.PrepareEndedLine(t.Repo, row, link)
	ask, err := p.db.AddAsk(ctx, domain.Ask{
		Task: asked, From: warm.Preparer, Key: "prepare-ended@" + string(t.ID), Kind: domain.AskQuestion, Text: line,
		Answered: true, Answer: "ended", By: warm.Preparer, Decision: line, Delivery: domain.AnswerDue,
	})
	if err == nil && ask.Delivery == domain.AnswerDue {
		_, err = p.deliver(ctx, ask, "")
	}
	logUntold(ctx, t, err)
}

func logUntold(ctx context.Context, t domain.Task, err error) {
	if err != nil {
		slog.WarnContext(ctx, "the thread was not told how its Prepare ended", "prepare", t.ID, "thread", t.Prepare.Asked, "err", err)
	}
}
