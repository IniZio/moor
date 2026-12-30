package domain

import (
	"cmp"
	"slices"
	"time"
)

// EarlierRunKeep is how long a finished run keeps its containers once a newer run of the same work exists. The
// newest run keeps them for the keep window, so a result that was not what the person wanted can still be steered.
const EarlierRunKeep = 30 * time.Minute

// Work is the piece of work a task is one run of. It is the group a newer event supersedes in, which is the
// repository, spec, event source and event group (a pull request, or a branch), and for a plain prompt, which has
// no event, the repository and the person who typed it. A chat thread's task is work of its own: the store tells it by
// the thread that holds it, which Work does not carry.
type Work struct {
	Repo   Repo
	Spec   SpecName
	Source EventSource
	Group  EventGroup
	// By is the person behind a plain prompt, and is empty for a task an event started.
	By Person
}

func (t Task) Work() Work {
	if t.Event == nil || t.Spec == nil {
		return Work{Repo: t.Repo, By: t.StartedBy}
	}
	return Work{Repo: t.Repo, Spec: t.Spec.Name, Source: t.Event.Source, Group: t.Event.Group}
}

func (t Task) Ended() bool { return t.State == Done || t.State == Failed || t.State == Unanswered }

// KeptUntil is when a done or failed task stops keeping its containers, and zero for a task that keeps them for good.
// newer says a task of the same work started after it. Such a task keeps them for EarlierRunKeep after it ended, or
// for its own keep window if that ends first.
func (t Task) KeptUntil(newer bool) time.Time {
	until := t.KeepUntil
	if early := t.EndedAt.Add(EarlierRunKeep); newer && !t.EndedAt.IsZero() && (until.IsZero() || early.Before(until)) {
		until = early
	}
	return until
}

// KeepsSession tells whether t's agent still has its session at now, to work in and call moor from: t lives, or is done
// inside its keep window.
func (t Task) KeepsSession(now time.Time, newer bool) bool {
	return t.State.Live() || t.State == Done && t.Kept(now, newer)
}

// Kept tells whether a done or failed task still keeps its containers at now.
func (t Task) Kept(now time.Time, newer bool) bool {
	until := t.KeptUntil(newer)
	return t.Ended() && (until.IsZero() || now.Before(until))
}

// ContainersGone tells whether an ended task's containers were removed at the end of its keep window, so a line to it
// starts it again rather than going into its session.
func (t Task) ContainersGone(now time.Time, newer bool) bool {
	return t.Ended() && !t.KeptUntil(newer).IsZero() && !t.Kept(now, newer)
}

// OverKept names the ended tasks of ts beyond the keep that ended most recently, earliest ended first and a tie by id.
// Live tasks neither count nor are named.
func OverKept(ts []Task, keep int) []TaskID {
	var ended []Task
	for _, t := range ts {
		if t.Ended() {
			ended = append(ended, t)
		}
	}
	if len(ended) <= keep {
		return nil
	}
	slices.SortFunc(ended, func(a, b Task) int { return cmp.Or(a.EndedAt.Compare(b.EndedAt), cmp.Compare(a.ID, b.ID)) })
	out := make([]TaskID, len(ended)-keep)
	for i := range out {
		out[i] = ended[i].ID
	}
	return out
}

// KeepUntilOnEnd is KeepUntilOnEnd for t as it ends at now: a task in a held Box keeps nothing past its end, as the
// Box it worked in is its owner's and stays.
func (t Task) KeepUntilOnEnd(from State, now time.Time, window time.Duration) time.Time {
	if t.InBox != "" {
		return now
	}
	return KeepUntilOnEnd(from, t.State, now, window)
}

// KeepUntilOnEnd is the end of the keep window of a task that ends at now. One that failed before its session
// started has nothing to steer, so its window ends at once. A window of no length never ends.
func KeepUntilOnEnd(from, to State, now time.Time, window time.Duration) time.Time {
	switch {
	case to == Failed && (from == Queued || from == Starting):
		return now
	case window <= 0:
		return time.Time{}
	}
	return now.Add(window)
}
