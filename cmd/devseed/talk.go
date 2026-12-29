package main

import (
	"context"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// conversation is a task in the middle of a talk with its agent: a person's line, the agent's prose, tool calls with one
// failed, a plan and an ask, so the task page has every row of its conversation to draw.
var conversation = scene{
	by: "Mia", repo: "example-org/shop-api", prompt: "Move the CI images to Node 22 and check the tests still pass", ago: 14 * time.Minute, setUp: true,
	then: steps(
		say(domain.RolePerson, "Also look at .nvmrc, the README says to run nvm use."),
		say(domain.RoleAgent, "Looking for every place the Node version is pinned."),
		callAt("t1", "Bash", "grep -rn node: docker/ .github/workflows/", domain.ToolCompleted),
		callAt("t2", "Read", "docker/ci.Dockerfile", domain.ToolCompleted),
		callAt("t3", "Read", ".github/workflows/test.yml", domain.ToolCompleted),
		say(domain.RoleAgent, "Two images and one workflow pin Node 20. Changing them to 22."),
		callAt("t4", "Edit", "Edited 3 files", domain.ToolCompleted),
		callAt("t5", "Bash", "npm test", domain.ToolCompleted),
		callAt("t6", "Bash", "make integration did not finish", domain.ToolFailed),
		planAt([]string{"completed", "completed", "in_progress", "pending"}),
		askedIn("n1", ".nvmrc still says 20. Should it say 22 too?", "Leave it", "Set it to 22"),
	),
}

// talking is a running task with a conversation and nothing asked, so its message box is open.
var talking = scene{
	by: "Sam", repo: "example-org/shop-api", prompt: "Bump the lint tool and fix what it reports", ago: 6 * time.Minute, setUp: true,
	then: steps(
		say(domain.RoleAgent, "Reading the lint config first."),
		callAt("t1", "Read", ".golangci.yml", domain.ToolCompleted),
		say(domain.RoleAgent, "Bumping the version and running it."),
	),
}

// twoQuestions is a task waiting on two open questions at once, for the status line that counts them.
var twoQuestions = scene{
	by: "Mia", repo: "example-org/shop-api", prompt: "Tidy the CI config and the Node pins", ago: 9 * time.Minute, setUp: true,
	then: steps(
		say(domain.RoleAgent, "Two things I cannot decide from the repository."),
		askedIn("q1", "Should the CI images move to Node 22?", "Yes", "Keep 20"),
		askedIn("q2", "Should .nvmrc change with them?", "Leave it", "Set it to 22"),
	),
}

// slacked is a task a person started in Slack, so its page names the writer there as it names one on GitHub, and the reply
// that went back to the thread.
// appliedPrepare is the Prepare that Mia's Apply of a setup line in the slacked thread queued, seeded right after it.
var appliedPrepare = scene{
	by: "Mia", repo: "example-org/shop-web", prompt: "Prepare this repository, so that later tasks start in a Box where its setup command has already run.",
	ago: 8 * time.Minute, applied: true, setUp: true, then: steps(published("Prepared: make setup ran in 2m 10s.")),
}

var slacked = scene{
	by: "Mia", repo: "example-org/shop-web", prompt: "Fix the login copy", ago: 12 * time.Minute, setUp: true,
	then: steps(
		saidOnSlack("Kai", "Also check the footer says the same."),
		say(domain.RoleAgent, "Changed the copy on the login page and the footer."),
		repliedOnSlack("Changed the copy and opened pull request #91."),
	),
}

const slackThread = "https://example-org.slack.com/archives/C0SHOP/p1766739600000100"

func saidOnSlack(name, text string) func(context.Context, *staged) error {
	return func(ctx context.Context, s *staged) error {
		s.wait(20 * time.Second)
		return s.appendRow(ctx, domain.KindMessage, domain.Said{By: "kai@example.com", Name: name, Text: text, Ref: "C0SHOP/1766739600.000100/1766739700.000200", URL: slackThread}.Line("seed-1"))
	}
}

func repliedOnSlack(text string) func(context.Context, *staged) error {
	return func(ctx context.Context, s *staged) error {
		s.wait(20 * time.Second)
		to := domain.Origin{Surface: domain.SurfaceSlack, Account: "Kai", URL: slackThread}
		return s.appendRow(ctx, domain.KindMessage, domain.Replied(domain.Reply{To: to, Key: "reply-slack-seed-1", Text: text}, domain.Posted{At: slackThread + "?thread_ts=1766739600.000100"}))
	}
}

func say(role, text string) func(context.Context, *staged) error {
	return func(ctx context.Context, s *staged) error {
		s.wait(20 * time.Second)
		d := domain.MessageData{Role: role, Text: text}
		if role == domain.RolePerson {
			d.By, d.Source = "Mia", domain.SourceTyped
		} else {
			d.Source = domain.SourceTranscript
		}
		return s.appendRow(ctx, domain.KindMessage, d)
	}
}

func callAt(id, name, title, status string) func(context.Context, *staged) error {
	return func(ctx context.Context, s *staged) error {
		s.wait(8 * time.Second)
		return s.appendRow(ctx, domain.KindTool, domain.ToolData{ID: id, Name: name, Title: title, Status: status, Started: s.clk.now})
	}
}

func planAt(statuses []string) func(context.Context, *staged) error {
	texts := []string{"Find every place the Node version is pinned", "Change the pins to 22", "Run the tests", "Open a draft pull request"}
	return func(ctx context.Context, s *staged) error {
		s.wait(5 * time.Second)
		var d domain.PlanData
		for i, st := range statuses {
			d.Entries = append(d.Entries, domain.PlanEntry{Text: texts[i], Status: st})
		}
		return s.appendRow(ctx, domain.KindPlan, d)
	}
}

// askedIn opens a question of the agent and writes the row that marks where it was asked.
func askedIn(key, text string, options ...string) func(context.Context, *staged) error {
	return func(ctx context.Context, s *staged) error {
		s.wait(10 * time.Second)
		st, err := asker(s.player)
		if err != nil {
			return err
		}
		a, err := st.AddAsk(ctx, domain.Ask{Task: s.id, Key: key, Kind: domain.AskQuestion, Text: text, Options: options})
		if err != nil {
			return wrap("ask", err)
		}
		if _, err = s.svc.Asked(ctx, s.id); err != nil {
			return wrap("asked", err)
		}
		_, err = s.svc.RecordAsk(ctx, s.id, domain.AskDataOf(a, domain.AskCreated))
		return wrap("ask row", err)
	}
}
