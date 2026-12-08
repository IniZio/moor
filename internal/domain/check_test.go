package domain

import "testing"

func TestAPassVerdictIsASuccessAndAnyOtherVerdictIsNeutral(t *testing.T) {
	for _, c := range []struct {
		line  string
		want  CheckConclusion
		title string
	}{
		{"pass: 8 passed", CheckSuccess, "8 passed"},
		{"Pass: 8 passed", CheckSuccess, "8 passed"},
		{"fail: 1 regression, 6 passed", CheckNeutral, "1 regression, 6 passed"},
		{"blocked: app did not start", CheckNeutral, "app did not start"},
		{"pass", CheckSuccess, "pass"},
		{"passed all five flows", CheckNeutral, "passed all five flows"},
		{"Five of five flows passed: all good", CheckNeutral, "Five of five flows passed: all good"},
		{"  fail:   spaced  ", CheckNeutral, "spaced"},
		{"fail:", CheckNeutral, "fail:"},
	} {
		got, title := VerdictCheck(c.line)
		if got != c.want || title != c.title {
			t.Errorf("%q: %s %q, want %s %q", c.line, got, title, c.want, c.title)
		}
	}
}

func TestACheckIsNamedAfterItsTaskSpec(t *testing.T) {
	if got := CheckName("Regression check"); got != "moor / Regression check" {
		t.Errorf("name %q", got)
	}
}

func TestOnlyATaskAnEventStartedIsEventStarted(t *testing.T) {
	ev := &Event{Source: "github", Group: "o/r#1", Rev: "abc"}
	spec := &Spec{Name: "s", File: "f"}
	for name, c := range map[string]struct {
		task Task
		want bool
	}{
		"event":     {Task{Spec: spec, Event: ev, StartedBy: EventPerson("github")}, true},
		"person":    {Task{Spec: spec, Event: ev, StartedBy: "Mia"}, false},
		"draft":     {Task{Spec: spec, Event: ev, StartedBy: EventPerson("github"), DraftOf: "x"}, false},
		"measured":  {Task{Spec: spec, Event: &Event{Source: "github", Group: ev.Group.ForTry("t1"), Rev: "abc"}, StartedBy: EventPerson("github")}, false},
		"no event":  {Task{Spec: spec, StartedBy: EventPerson("github")}, false},
		"free text": {Task{StartedBy: "Mia"}, false},
	} {
		if got := c.task.EventStarted(); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestARevisionShortensToSevenCharacters(t *testing.T) {
	if got := Revision("a1b2c3d4e5f6").Short(); got != "a1b2c3d" {
		t.Errorf("short %q", got)
	}
	if got := Revision("abc").Short(); got != "abc" {
		t.Errorf("short %q", got)
	}
}
