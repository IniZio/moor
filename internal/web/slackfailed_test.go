package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// sweptTask is a saved task's run that ended done with no pull request to comment on.
func sweptTask(rows *script) (domain.Task, []domain.EventRow) {
	rows = rows.setUp().state(min2(4, 0), domain.Running, domain.Done, "answered")
	t := taskIn(rows.id, domain.Done)
	t.Spec = &domain.Spec{Name: "cve-sweep", File: "cve-sweep.yaml"}
	t.EndedAt = start.Add(min2(4, 0))
	return t, rows.rows
}

func outputsOf(t *testing.T, task domain.Task, rows []domain.EventRow) (runView, string) {
	t.Helper()
	v := (&server{deps: Deps{Now: func() time.Time { return start.Add(time.Hour) }}}).run(context.Background(), task, rows)
	var html strings.Builder
	if err := outputRows(v).Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	return v, html.String()
}

func TestAFailedSlackPostIsAnOutputRowThatSaysNotPostedAndWhy(t *testing.T) {
	task, rows := sweptTask((&script{id: "41"}))
	rows = (&script{id: "41", rows: rows}).note(min2(4, 1), domain.PhaseSlackFailed, "Slack answered channel_not_found").rows
	v, html := outputsOf(t, task, rows)
	if v.Slack == nil || v.Slack.Text != "Message to Slack" || v.Slack.At != "not posted: Slack answered channel_not_found" {
		t.Fatalf("slack = %+v", v.Slack)
	}
	wantIn(t, "outputs", html, "Message to Slack", "not posted: Slack answered channel_not_found")
	if v.Actions.Repost {
		t.Error("a failed Slack post offers Repost, which only posts the comment")
	}
}

func TestATaskWithNoSlackFailureShowsNoSlackRow(t *testing.T) {
	task, rows := sweptTask((&script{id: "41"}))
	v, html := outputsOf(t, task, rows)
	if v.Slack != nil || strings.Contains(html, "Slack") {
		t.Errorf("slack = %+v, html %s", v.Slack, html)
	}
}

// A Slack or portal reason is a sentence, so it sits on its own line under the label and wraps on a phone, where a
// one-line meta would push the label out.
func TestAFailedSlackPostPutsItsReasonOnALineOfItsOwn(t *testing.T) {
	task, rows := sweptTask((&script{id: "41"}))
	rows = (&script{id: "41", rows: rows}).note(min2(4, 1), domain.PhaseSlackFailed, "the organisation has no secret named slack").rows
	_, html := outputsOf(t, task, rows)
	row := html[strings.LastIndex(html[:strings.Index(html, "Message to Slack")], "<span class=\"os-list-row\""):]
	wantIn(t, "slack row", row, `data-layout="stacked"`, `<span class="os-list-summary">not posted: the organisation has no secret named slack</span>`)
}
