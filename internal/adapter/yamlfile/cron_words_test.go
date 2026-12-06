package yamlfile_test

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func TestAScheduleIsSaidInWordsWithItsZoneNamed(t *testing.T) {
	const hk, london, ny = "Asia/Hong_Kong", "Europe/London", "America/New_York"
	for _, c := range []struct{ cron, zone, want string }{
		{"30 9 * * *", hk, "Every day at 09:30, Hong Kong time"},
		{"0 6 * * 1", "", "Every Monday at 06:00, UTC"},
		{"0 6 * * mon", "UTC", "Every Monday at 06:00, UTC"},
		{"0 9 * * 1-5", london, "Every weekday at 09:00, London time"},
		{"0 9 * * mon-fri", london, "Every weekday at 09:00, London time"},
		{"15 17 * * 1,3,5", ny, "Every Monday, Wednesday and Friday at 17:15, New York time"},
		{"0 8 * * 6,0", "", "Every Saturday and Sunday at 08:00, UTC"},
		{"5 0 * * 0", hk, "Every Sunday at 00:05, Hong Kong time"},
		{"* * * * *", hk, "Every minute"},
		{"*/15 * * * *", "", "Every 15 minutes"},
		{"0 * * * *", hk, "Every hour"},
		{"20 * * * *", "", "Every hour, 20 minutes past"},
	} {
		got, ok := yamlfile.Crons{}.Words(domain.ScheduleOn{Cron: c.cron, Timezone: c.zone})
		if !ok || got != c.want {
			t.Errorf("%q in %q: %q, %v; want %q", c.cron, c.zone, got, ok, c.want)
		}
	}
}

// A shape the words do not cover is left to its cron text, which the caller shows.
func TestAScheduleWithNoWordsGivesNone(t *testing.T) {
	for _, cron := range []string{"30 9 1 * *", "0 9 * 1 *", "0 9-17 * * 1-5", "*/15 9 * * *", "0 */6 * * *", "0,30 9 * * *", "0 9,17 * * *", "0 9 * * */2", "nonsense", ""} {
		if got, ok := (yamlfile.Crons{}).Words(domain.ScheduleOn{Cron: cron}); ok {
			t.Errorf("%q: said %q", cron, got)
		}
	}
}

func TestTheNextStartIsFoundInTheEntrysZone(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		name, cron, zone, now, want string
	}{
		// 09:30 in Hong Kong is 01:30 UTC, which has passed on Sunday 6 December at 11:40.
		{"a daily start in a zone ahead of UTC", "30 9 * * *", "Asia/Hong_Kong", "2026-12-06T11:40:00Z", "2026-12-07T01:30:00Z"},
		{"a daily start later today", "30 9 * * *", "Asia/Hong_Kong", "2026-12-06T00:10:00Z", "2026-12-06T01:30:00Z"},
		{"a Monday start from a Sunday", "0 6 * * 1", "", "2026-12-06T11:40:00Z", "2026-12-07T06:00:00Z"},
		// Friday 11 December 12:00 UTC is past 09:00 in London, so the next weekday start is Monday.
		{"a weekday start from Friday noon", "0 9 * * 1-5", "Europe/London", "2026-12-11T12:00:00Z", "2026-12-14T09:00:00Z"},
		// New York is five hours behind UTC in December, so 17:15 on Wednesday is 22:15 UTC.
		{"a weekly start behind UTC", "15 17 * * 3", "America/New_York", "2026-12-06T11:40:00Z", "2026-12-09T22:15:00Z"},
		{"the minute after now, never now itself", "*/15 * * * *", "", "2026-12-06T11:45:00Z", "2026-12-06T12:00:00Z"},
	} {
		got, ok := yamlfile.Crons{}.Next(domain.ScheduleOn{Cron: c.cron, Timezone: c.zone}, at(c.now))
		if !ok || !got.Equal(at(c.want)) {
			t.Errorf("%s: %v, %v; want %s", c.name, got, ok, c.want)
		}
	}
	for _, bad := range []domain.ScheduleOn{{Cron: "nonsense"}, {Cron: "0 6 * * 1", Timezone: "Nowhere/City"}} {
		if got, ok := (yamlfile.Crons{}).Next(bad, at("2026-12-06T11:40:00Z")); ok {
			t.Errorf("%+v: next %v", bad, got)
		}
	}
}
