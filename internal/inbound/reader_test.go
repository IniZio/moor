package inbound_test

import (
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
)

func firing(t *testing.T, cron, rev string) domain.EventText {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"repository": map[string]string{"full_name": "example-org/shop-web", "html_url": "https://github.com/example-org/shop-web"}, "schedule": cron})
	if err != nil {
		t.Fatal(err)
	}
	text, ok := inbound.Reader{}.ReadEvent(domain.Event{Source: inbound.Source, Group: "tasks/deps.yaml@github.com/example-org/shop-web", Rev: domain.Revision(rev), Context: raw})
	if !ok {
		t.Fatal("the reader cannot read a schedule firing")
	}
	return text
}

func TestAScheduleFiringIsWordedFromItsScheduleNotTheDayItFired(t *testing.T) {
	cases := map[string]struct{ cron, rev, want string }{
		"daily, fired on a Monday": {"30 9 * * *", "2026-11-30T09:30 Asia/Hong_Kong", "schedule, daily 09:30"},
		"weekly on Monday":         {"0 6 * * 1", "2026-11-30T06:00 UTC", "schedule, Monday 06:00"},
		"weekly on Sunday as 7":    {"0 6 * * 7", "2026-11-29T06:00 UTC", "schedule, Sunday 06:00"},
		"monthly":                  {"0 6 1 * *", "2026-12-01T06:00 UTC", "schedule, 0 6 1 * *"},
	}
	for name, c := range cases {
		if got := firing(t, c.cron, c.rev).Subject; got != c.want {
			t.Errorf("%s: the firing reads %q, want %q", name, got, c.want)
		}
	}
}

func TestAScheduleFiringSaysAScheduleStartedTheTask(t *testing.T) {
	if got := firing(t, "30 9 * * *", "2026-11-30T09:30 Asia/Hong_Kong").Starter; got != "a schedule" {
		t.Errorf("the starter reads %q, want a schedule", got)
	}
}
