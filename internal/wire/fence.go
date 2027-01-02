package wire

import "fmt"

// Verdict is what a slot does with a launch aimed at its task.
type Verdict uint8

const (
	Start Verdict = iota + 1
	Join
	Refuse
)

// NoLaunch is a runner's refusal of an op aimed at a launch of a task it does not run, as before the task's desk is
// there or after it is gone.
const NoLaunch = "the host does not run this launch of the task"

// BoxAsleep is a runner's refusal of a reach into the Box name of a launch, which the host keeps paused.
func BoxAsleep(name string) string {
	return fmt.Sprintf("Box %s is asleep. A message to its task wakes it", name)
}

// NoExec is a runner's refusal of a wait or kill of exec n, which the Box name has no record of.
func NoExec(name string, n int) string { return fmt.Sprintf("Box %s has no exec %d", name, n) }

// Newer reports whether a aims at a later box generation than b, or at a later run of the same one.
func Newer(a, b Fence) bool {
	return a.Gen > b.Gen || (a.Gen == b.Gen && a.Run > b.Run)
}

// Admit decides a launch k against the fence of the job running in the task's slot, nil when none
// runs. An equal fence joins the running job, an older one is refused, a newer one replaces it. A
// fence of another task is refused: a slot holds one task.
func Admit(running *Fence, k Fence) Verdict {
	switch {
	case running == nil:
		return Start
	case running.Task != k.Task:
		return Refuse
	case *running == k:
		return Join
	case Newer(*running, k):
		return Refuse
	}
	return Start
}
