package domain

import (
	"testing"
	"time"
)

func TestASleepAfterIsADurationFromFiveMinutesToTwelveHoursOrNever(t *testing.T) {
	for in, want := range map[string]time.Duration{"90m": 90 * time.Minute, "2h": 2 * time.Hour, "5m": 5 * time.Minute, "12h": 12 * time.Hour, "0": 0, "never": 0} {
		if got, err := ParseSleepAfter(in); err != nil || got != want {
			t.Errorf("%q reads %v, %v, want %v", in, got, err, want)
		}
	}
	want := "A Box sleeps after 5 minutes to 12 hours without use: send a duration such as \"90m\" or \"2h\", or \"never\"."
	for _, in := range []string{"13h", "-1h", "10s", "4m59s", "soon"} {
		if _, err := ParseSleepAfter(in); err == nil || err.Error() != want {
			t.Errorf("%q: %v, want %q", in, err, want)
		}
	}
}

func TestARunningBoxSleepsOnceItsLastUseIsOlderThanItsSleepAfter(t *testing.T) {
	made := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	b := Box{State: HeldBoxRunning, SleepAfter: time.Hour, CreatedAt: made, ChangedAt: made}
	if b.SleepsBy(made.Add(59 * time.Minute)) {
		t.Error("a Box made 59 minutes ago sleeps, want it awake for its hour")
	}
	if !b.SleepsBy(made.Add(time.Hour)) {
		t.Error("a Box made an hour ago with no use does not sleep")
	}
	used := b
	used.UsedAt = made.Add(50 * time.Minute)
	if used.SleepsBy(made.Add(90 * time.Minute)) {
		t.Error("a Box used 40 minutes ago sleeps")
	}
	never := b
	never.SleepAfter = 0
	working := b
	working.Task = "12"
	asleep := b
	asleep.State = HeldBoxAsleep
	for name, o := range map[string]Box{"sleep_after zero": never, "a task works in it": working, "asleep already": asleep} {
		if o.SleepsBy(made.Add(100 * time.Hour)) {
			t.Errorf("%s: it sleeps", name)
		}
	}
}

func TestASleepAfterReadsAsAPersonTypesIt(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "never", time.Hour: "1h", 90 * time.Minute: "1h30m", 45 * time.Minute: "45m"} {
		if got := SleepAfterWords(d); got != want {
			t.Errorf("%v reads %q, want %q", d, got, want)
		}
	}
}
