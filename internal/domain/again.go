package domain

import "slices"

// ThreadRetried refuses a retry of a thread's task whose thread another retry took first.
const ThreadRetried = "The thread was retried already."

// Again is the task a retry of t starts as id for by: the same kind of task with the same inputs, so t's own repository
// (or none, for a thread's), the access it held, and its thread mark all travel. A retry builds its task here alone, so a
// fact a task gains is copied, or refused, in one place. The caller sets what a retry may change: the launcher, its
// experiment arms and the task's spec.
func (t Task) Again(id TaskID, by Person) Task {
	return Task{
		ID: id, Repo: t.Repo, Prompt: t.Prompt, ReviewPrompt: t.ReviewPrompt,
		StartedBy: by, Ref: t.Ref, State: Queued, Repos: slices.Clone(t.Repos),
		OwnsNoRepo: t.OwnsNoRepo, InThread: t.InThread,
		Host:        t.Host,
		PersonWaits: StartedFrom{By: by}.PersonWaits(),
	}
}
