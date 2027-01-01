package domain

import "testing"

func TestThreadLineAsleep(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		task Task
		f    ThreadFacts
		want string
	}{
		{"idle, its Boxes asleep", Task{State: Waiting, Awaits: AwaitsIdleParked}, ThreadFacts{}, "Idle: mention @moor here to continue"},
		{"asked, its Boxes asleep", Task{State: Waiting, Awaits: AwaitsParked}, ThreadFacts{}, "Needs you"},
		{"idle, a Box stopped", Task{State: Waiting, Awaits: AwaitsIdleParked}, ThreadFacts{Stopped: true}, "Idle: its Boxes are stopped, and a mention of @moor here starts them again"},
		{"asked, a Box stopped", Task{State: Waiting, Awaits: AwaitsParked}, ThreadFacts{Stopped: true}, "Needs you. Its Boxes are stopped, and answering it, with its button or a mention of @moor here, starts them again"},
	}
	for _, c := range cases {
		if got := ThreadLine(c.task, c.f); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestTheSlotBackLineSaysBoxesAreStoppedOnlyWhenOneIs(t *testing.T) {
	t.Parallel()
	const back = "moor: this task has its host slot again."
	stopped := back + " Its Boxes are stopped with their files kept: box_start one before a command in it."
	for name, c := range map[string]struct {
		boxes []NamedBox
		want  string
	}{
		"no Box":         {nil, back},
		"every Box woke": {[]NamedBox{{Name: MainBox, State: BoxReady}, {Name: "db", State: BoxReady}}, back},
		"one stopped":    {[]NamedBox{{Name: MainBox, State: BoxReady}, {Name: "db", State: BoxStopped}}, stopped},
		"one failed":     {[]NamedBox{{Name: MainBox, State: BoxFailed}}, stopped},
	} {
		if got := SlotBackWords(c.boxes); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
