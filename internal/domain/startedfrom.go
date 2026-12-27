package domain

// StartedFrom is how a task came to be: By is who started it by hand, ByPerson its event's Occurrence.ByPerson, and Parent
// the task that started it, nil for none.
type StartedFrom struct {
	By       Person
	ByPerson bool
	Parent   *Task
}

// PersonWaits tells whether a person waits on a task started this way: as on its parent, else when a person started it by
// hand or its event is about a person's work.
func (o StartedFrom) PersonWaits() bool {
	if o.Parent != nil {
		return o.Parent.PersonWaits
	}
	return o.By.Decides() || o.ByPerson
}
