package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

type fixedReader struct{ text domain.EventText }

func (f fixedReader) ReadEvent(domain.Event) (domain.EventText, bool) { return f.text, true }

func TestAScheduledTaskSaysAScheduleStartedItAndWhich(t *testing.T) {
	task := taskIn("2", domain.Done)
	task.Spec = &domain.Spec{Name: "Dependency check", File: "tasks/deps.yaml"}
	task.Event = &domain.Event{Source: "portal", Group: "tasks/deps.yaml@github.com/example-org/shop-web", Rev: "2026-11-30T09:30 Asia/Hong_Kong"}
	task.StartedBy = domain.EventStarterPrefix + "portal"
	reader := fixedReader{domain.EventText{Subject: "schedule, daily 09:30", Starter: "a schedule"}}
	s := &server{deps: Deps{Events: domain.EventReaders{"portal": reader}, Now: func() time.Time { return start.Add(4 * time.Minute) }}}
	var html strings.Builder
	if err := summaryPane(s.run(context.Background(), task, (&script{id: "2"}).setUp().rows)).Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	wantIn(t, "summary", html.String(), "Started by a schedule 4m ago", "schedule, daily 09:30")
	if strings.Contains(html.String(), "portal event") {
		t.Errorf("the summary names the source, not the schedule:\n%s", html.String())
	}
}
