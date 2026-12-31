package domain

import (
	"errors"
	"testing"
)

func TestOnlyThePersonWhoMadeAHeldBoxMayChangeIt(t *testing.T) {
	b := Box{Key: HeldBoxKey(1), Owner: "kai", Name: "api", State: HeldBoxRunning, Task: "12"}
	for _, act := range []BoxAct{ActStart, ActSleep, ActStop, ActDelete, ActClaim} {
		if err := b.Allows("kai", act); err != nil {
			t.Errorf("the owner may not %s their Box: %v", act, err)
		}
		err := b.Allows("ann", act)
		if !errors.Is(err, ErrNotBoxOwner) {
			t.Errorf("ann may %s Kai's Box, though she sees its task: %v", act, err)
		}
	}
	if got := ErrNotBoxOwner.Error(); got != "Only the person who made this Box can change it." {
		t.Errorf("the refusal reads %q", got)
	}
}

func TestOnlyTheOwnerEntersAHeldBoxAlsoWhileATaskWorksInIt(t *testing.T) {
	working := Box{Key: HeldBoxKey(1), Owner: "kai", Name: "api", State: HeldBoxRunning, Task: "12"}
	idle := working
	idle.Task = ""
	for _, c := range []struct {
		name string
		b    Box
		by   Person
		ok   bool
	}{
		{"the owner of an idle Box", idle, "kai", true},
		{"the owner, with a task working in it", working, "kai", true},
		{"someone else, with a task working in it", working, "ann", false},
		{"someone else, with no task in it", idle, "ann", false},
	} {
		err := c.b.Allows(c.by, ActEnter)
		if (err == nil) != c.ok {
			t.Errorf("%s: entering gives %v, want allowed %v", c.name, err, c.ok)
		}
		if err != nil && !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: a refused entry is %v, want not found", c.name, err)
		}
	}
}

func TestAHeldBoxKeyIsNeitherATaskNorAWarmBuild(t *testing.T) {
	key := HeldBoxKey(7)
	if key != "box-7" || !IsHeldBox(key) || IsWarmBuild(key) {
		t.Errorf("key %q: held %v, warm %v", key, IsHeldBox(key), IsWarmBuild(key))
	}
	for _, id := range []TaskID{"7", "warm-0123abcd"} {
		if IsHeldBox(id) {
			t.Errorf("%q reads as a held Box", id)
		}
	}
}

// refusalWords is the sentence of a BoxRefusal err is, empty for no error or any other.
func refusalWords(err error) string {
	var refusal BoxRefusal
	if errors.As(err, &refusal) {
		return string(refusal)
	}
	return ""
}

func TestWhoMayStartATaskInAHeldBoxNowAndWhyNot(t *testing.T) {
	box := func(state HeldBoxState, task TaskID) Box {
		return Box{Key: HeldBoxKey(1), Owner: "kai", Name: "api", State: state, Reason: "no image", Task: task}
	}
	for _, c := range []struct {
		name string
		b    Box
		by   Person
		want string
		is   error
		wait bool
	}{
		{"running with no task", box(HeldBoxRunning, ""), "kai", "", nil, false},
		{"asleep with no task", box(HeldBoxAsleep, ""), "kai", "", nil, false},
		{"asked by another person", box(HeldBoxRunning, ""), "ann", "", ErrNotBoxOwner, false},
		{"being made", box(HeldBoxCreating, ""), "kai", "Box api is still being made. Start this task with wait and it starts when the Box is ready.", nil, false},
		{"being made, to wait", box(HeldBoxCreating, ""), "kai", "", nil, true},
		{"failed", box(HeldBoxFailed, ""), "kai", "Box api failed, so a task cannot start in it: no image", nil, false},
		{"stopped", box(HeldBoxStopped, ""), "kai", "Box api is stopped, so a task cannot start in it.", nil, false},
		{"deleted", box(HeldBoxDeleted, ""), "kai", "", ErrNotFound, false},
		{"running with a task working in it", box(HeldBoxRunning, "41"), "kai", "Box api has task 41 working in it. Start this task with wait and it starts when that one ends, or start it in another Box.", nil, false},
		{"asleep with a task working in it", box(HeldBoxAsleep, "41"), "kai", "Box api has task 41 working in it. Start this task with wait and it starts when that one ends, or start it in another Box.", nil, false},
		{"running with a task working in it, to wait", box(HeldBoxRunning, "41"), "kai", "", nil, true},
		{"failed with a task waiting", box(HeldBoxFailed, ""), "kai", "Box api failed, so a task cannot start in it: no image", nil, true},
		{"another person's with a task working in it, to wait", box(HeldBoxRunning, "41"), "ann", "", ErrNotBoxOwner, true},
	} {
		err := c.b.Claimable(c.by, c.wait)
		if c.is != nil {
			if !errors.Is(err, c.is) {
				t.Errorf("%s: %v, want %v", c.name, err, c.is)
			}
			continue
		}
		if got := refusalWords(err); got != c.want {
			t.Errorf("%s: %v, want the refusal %q", c.name, err, c.want)
		}
	}
}

func TestWhatABoxSaysOfAQueuedTaskNowAndWhetherThatLasts(t *testing.T) {
	box := func(state HeldBoxState, task TaskID) Box {
		return Box{Key: HeldBoxKey(1), Owner: "kai", Name: "api", State: state, Reason: "no image", Task: task}
	}
	for _, c := range []struct {
		name  string
		b     Box
		why   string
		never bool
	}{
		{"running and free", box(HeldBoxRunning, ""), "", false},
		{"asleep and free", box(HeldBoxAsleep, ""), "", false},
		{"holding the task itself", box(HeldBoxRunning, "7"), "", false},
		{"being made", box(HeldBoxCreating, ""), "Box api is still being made. This task starts once it is ready.", false},
		{"working for another task", box(HeldBoxRunning, "41"), "Box api has task 41 working in it. This task starts once that one ends.", false},
		{"stopped", box(HeldBoxStopped, ""), "Box api is stopped, so a task cannot start in it.", false},
		{"failed while it was made", box(HeldBoxFailed, ""), "Box api failed, so a task cannot start in it: no image", true},
		{"deleted", box(HeldBoxDeleted, ""), "Box api was deleted, so a task cannot start in it.", true},
	} {
		if why, never := c.b.Takes("7"); why != c.why || never != c.never {
			t.Errorf("%s: %q, %v, want %q, %v", c.name, why, never, c.why, c.never)
		}
	}
}
