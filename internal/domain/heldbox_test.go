package domain

import (
	"errors"
	"testing"
)

func TestOnlyThePersonWhoMadeAHeldBoxMayChangeIt(t *testing.T) {
	b := Box{Key: HeldBoxKey(1), Owner: "kai", Name: "api", State: HeldBoxRunning, Task: "12"}
	for _, act := range []BoxAct{ActStart, ActSleep, ActStop, ActDelete, ActClaim} {
		if err := b.Allows("kai", act, true); err != nil {
			t.Errorf("the owner may not %s their Box: %v", act, err)
		}
		err := b.Allows("ann", act, true)
		if !errors.Is(err, ErrNotBoxOwner) {
			t.Errorf("ann may %s Kai's Box, though she sees its task: %v", act, err)
		}
	}
	if got := ErrNotBoxOwner.Error(); got != "Only the person who made this Box can change it." {
		t.Errorf("the refusal reads %q", got)
	}
}

func TestTheOwnerAndWhoeverSeesTheTaskInAHeldBoxMayEnterIt(t *testing.T) {
	working := Box{Key: HeldBoxKey(1), Owner: "kai", Name: "api", State: HeldBoxRunning, Task: "12"}
	idle := working
	idle.Task = ""
	for _, c := range []struct {
		name     string
		b        Box
		by       Person
		seesTask bool
		ok       bool
	}{
		{"the owner of an idle Box", idle, "kai", false, true},
		{"someone who sees the task working in it", working, "ann", true, true},
		{"someone who does not see the task working in it", working, "ann", false, false},
		{"someone else, with no task in it", idle, "ann", true, false},
	} {
		err := c.b.Allows(c.by, ActEnter, c.seesTask)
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
	}{
		{"running with no task", box(HeldBoxRunning, ""), "kai", "", nil},
		{"asleep with no task", box(HeldBoxAsleep, ""), "kai", "", nil},
		{"asked by another person", box(HeldBoxRunning, ""), "ann", "", ErrNotBoxOwner},
		{"being made", box(HeldBoxCreating, ""), "kai", "Box api is still being made, so a task cannot start in it yet.", nil},
		{"failed", box(HeldBoxFailed, ""), "kai", "Box api failed, so a task cannot start in it: no image", nil},
		{"stopped", box(HeldBoxStopped, ""), "kai", "Box api is stopped, so a task cannot start in it.", nil},
		{"deleted", box(HeldBoxDeleted, ""), "kai", "", ErrNotFound},
		{"running with a task working in it", box(HeldBoxRunning, "41"), "kai", "Box api has task 41 working in it. Start this task once that one ends, or in another Box.", nil},
		{"asleep with a task working in it", box(HeldBoxAsleep, "41"), "kai", "Box api has task 41 working in it. Start this task once that one ends, or in another Box.", nil},
	} {
		err := c.b.Claimable(c.by)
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
