package yamlfile

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// weekDays is the week as a person reads it, Monday first, with the cron number of each day.
var weekDays = [7]struct {
	name, short string
	cron        int
}{{"Monday", "mon", 1}, {"Tuesday", "tue", 2}, {"Wednesday", "wed", 3}, {"Thursday", "thu", 4}, {"Friday", "fri", 5}, {"Saturday", "sat", 6}, {"Sunday", "sun", 0}}

// Words says in plain English when the entry starts a task, such as "Every day at 09:30, Hong Kong time". It words
// every minute, every N minutes, every hour, and a time of day on every day, on weekdays or on named days of the week,
// and says false for any other cron, which the caller shows as it is written.
func (Crons) Words(s domain.ScheduleOn) (string, bool) {
	if _, _, ok := scheduleOf(s); !ok {
		return "", false
	}
	f := strings.Fields(s.Cron)
	if len(f) != 5 || f[2] != "*" || f[3] != "*" {
		return "", false
	}
	minute, hour, days := f[0], f[1], f[4]
	if hour == "*" && days == "*" {
		return everyPartOfAnHour(minute)
	}
	m, okMinute := number(minute)
	h, okHour := number(hour)
	day, okDays := dayWords(days)
	if !okMinute || !okHour || !okDays {
		return "", false
	}
	return fmt.Sprintf("Every %s at %02d:%02d, %s", day, h, m, zoneWords(s.Timezone)), true
}

// everyPartOfAnHour words a minute field when the hour and the days leave the entry running all day.
func everyPartOfAnHour(minute string) (string, bool) {
	if minute == "*" {
		return "Every minute", true
	}
	if step, ok := strings.CutPrefix(minute, "*/"); ok {
		if n, ok := number(step); ok && n > 1 {
			return fmt.Sprintf("Every %d minutes", n), true
		}
		return "", false
	}
	switch n, ok := number(minute); {
	case !ok:
		return "", false
	case n == 0:
		return "Every hour", true
	case n == 1:
		return "Every hour, 1 minute past", true
	default:
		return fmt.Sprintf("Every hour, %d minutes past", n), true
	}
}

// number reads a field that is one whole number.
func number(field string) (int, bool) {
	n, err := strconv.Atoi(field)
	return n, err == nil && field == strconv.Itoa(n)
}

// dayWords names the days a day-of-week field lists: "day" for all, "weekday" for Monday to Friday, else the days.
// A field with a step or a star among days is not worded.
func dayWords(field string) (string, bool) {
	if field == "*" {
		return "day", true
	}
	var on [7]bool
	for _, item := range strings.Split(field, ",") {
		if !markDays(&on, item) {
			return "", false
		}
	}
	var names []string
	for _, d := range weekDays {
		if on[d.cron] {
			names = append(names, d.name)
		}
	}
	switch {
	case len(names) == 7:
		return "day", true
	case slices.Equal(names, []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday"}):
		return "weekday", true
	case len(names) == 1:
		return names[0], true
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1], true
}

// markDays marks the days of one item of a day-of-week field, a day or a range of days, and says false for any other.
func markDays(on *[7]bool, item string) bool {
	from, to, isRange := strings.Cut(item, "-")
	a, ok := dayNumber(from)
	if !ok {
		return false
	}
	b := a
	if isRange {
		if b, ok = dayNumber(to); !ok || b < a {
			return false
		}
	}
	for d := a; d <= b; d++ {
		on[d%7] = true
	}
	return true
}

// dayNumber reads a day of the week as the cron library does, a number from 0 for Sunday or a three-letter name.
func dayNumber(s string) (int, bool) {
	if n, ok := number(s); ok {
		return n, n >= 0 && n <= 6
	}
	for _, d := range weekDays {
		if strings.EqualFold(s, d.short) {
			return d.cron, true
		}
	}
	return 0, false
}

// zoneWords names a time zone as a person says it: the last part of its IANA name, so Asia/Hong_Kong reads "Hong Kong
// time", and UTC for the zone an entry has with no name.
func zoneWords(name string) string {
	if name == "" || name == "UTC" {
		return "UTC"
	}
	return strings.ReplaceAll(name[strings.LastIndex(name, "/")+1:], "_", " ") + " time"
}
