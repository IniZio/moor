package main

import (
	"context"
	"log/slog"
	"net/url"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/warm"
	"github.com/IniZio/moor/internal/web"
)

// queueBuild queues a build of repo for by, marking each Prepare task it starts with the thread task asked and its ask
// apply, whose Apply queued it.
type queueBuild func(ctx context.Context, repo domain.Repo, by domain.Person, asked domain.TaskID, apply int64) (domain.BuildQueued, error)

// building gives a the warm service's build, which an Apply of a thread's setup line queues the repository's Prepare through.
func (a asks) building(build queueBuild) asks {
	a.build = build
	return a
}

// preparing queues the Prepare of repo for t's thread as the Prepare now button does for by, who sees with sight: the same
// function, the same sight check and the same refusals. It is the sentence that says whether preparing started, led by a
// space, and empty when this portal queues none. A Prepare that cannot be queued never fails the Apply, whose setup line is saved.
func (a asks) preparing(ctx context.Context, t domain.Task, ask domain.Ask, by domain.Person, sight domain.Sight) string {
	if a.build == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, promptsWithin)
	defer cancel()
	q, why, _, err := web.PrepareNow(ctx, func(ctx context.Context, repo domain.Repo, by domain.Person) (domain.BuildQueued, error) {
		return a.build(ctx, repo, by, t.ID, ask.ID)
	}, ask.Spec.Repo, by, sight)
	switch {
	case why != "":
		return " Preparing did not start: " + why
	case err != nil:
		slog.WarnContext(ctx, "an Apply's Prepare was not queued", "task", t.ID, "repo", ask.Spec.Repo, "err", err)
		return " Preparing did not start: moor could not queue it, so use Prepare now on the repository's page."
	}
	return " " + web.BuiltText(q)
}

// notPreparing is the sentence of an Apply that found its setup line saved before it, as after a restart between the
// save and the queue, led by a space: this Apply queued no Prepare. It is empty when this portal queues none.
func (a asks) notPreparing() string {
	if a.build == nil {
		return ""
	}
	return " Preparing was not started by this Apply: the setup line was saved before it, so use Prepare now on the repository's page."
}

// prepareEnds tells a thread how the Prepare its Apply queued ended.
type prepareEnds struct {
	db *store.Store
	// deliver types the answer of an ask to its agent, as the run page's answer route does.
	deliver   func(context.Context, domain.Ask, domain.Person) (domain.Ask, error)
	publicURL string
}

// ended types the thread whose Apply queued the Prepares that end tells of one line, once: how they ended, in fixed
// words, with the page that shows why as data: the Prepare task's page for one machine, the repository's page for more.
// The line goes through an ask of the thread stored answered in one write, so it is never open to the Inbox or a notice,
// and it reaches the agent as an answer does and wakes the thread. The ask's key names the Apply, so a second report of
// the same end finds the first, typed already, and types nothing.
func (p prepareEnds) ended(ctx context.Context, end domain.PrepareEnd) {
	if end.Thread == "" {
		return
	}
	line := end.Line(p.page(end))
	ask, err := p.db.AddAsk(ctx, domain.Ask{
		Task: end.Thread, From: warm.Preparer, Key: "prepare-ended@" + strconv.FormatInt(end.Apply, 10), Kind: domain.AskQuestion, Text: line,
		Answered: true, Answer: "ended", By: warm.Preparer, Decision: line, Delivery: domain.AnswerDue,
	})
	if err == nil && ask.Delivery == domain.AnswerDue {
		_, err = p.deliver(ctx, ask, "")
	}
	if err != nil {
		slog.WarnContext(ctx, "the thread was not told how its Prepare ended", "prepare", end.Task, "thread", end.Thread, "err", err)
	}
}

// page is where the person and the agent read why the Prepares of end ended as they did, empty with no public address.
func (p prepareEnds) page(end domain.PrepareEnd) string {
	if p.publicURL == "" {
		return ""
	}
	base := strings.TrimRight(p.publicURL, "/")
	if end.Machines > 1 {
		return base + "/repositories/" + string(end.Repo.Host) + "/" + string(end.Repo.Path)
	}
	return base + "/tasks/" + url.PathEscape(string(end.Task))
}
