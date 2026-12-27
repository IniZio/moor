package domain

// ReviewStep is where the first version of a task with a review prompt stands in its review. A first publish that the
// review holds back sets it, and it stays through the task's turns, asks and waits until the version is accepted, a
// second main version is published, or the task leaves its session in any other way. It is ReviewNone on every other
// task, a reopened one included.
type ReviewStep string

const (
	// ReviewNone is a task whose result waits for no review.
	ReviewNone ReviewStep = ""
	// ReviewOwed is a first version that waits for its review prompt, which has not gone in.
	ReviewOwed ReviewStep = "owed"
	// ReviewTyped is a review prompt typed between turns, so the next turn that ends is the review turn.
	ReviewTyped ReviewStep = "typed"
	// ReviewTaken is a review prompt the agent started a turn on. The end of that turn may be heard with the number of
	// the turn before it, as a turn that left shells running ends, so any turn end heard ends it.
	ReviewTaken ReviewStep = "taken"
)

// Waits tells whether the task's first version waits for its review.
func (r ReviewStep) Waits() bool { return r != ReviewNone }

// Untaken tells whether the review prompt still has to go in, or went in and the agent started no turn on it.
func (r ReviewStep) Untaken() bool { return r == ReviewOwed || r == ReviewTyped }
