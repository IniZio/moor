package domain

// StartReason is why a comment may not start a task, StartMay when it may. A caller words it for the person who asked.
type StartReason int

const (
	StartMay StartReason = iota
	// StartGone is a comment its source no longer has.
	StartGone
	// StartNotNew is an edit or a delete, which never starts a task.
	StartNotNew
	StartByBot
	// StartNoMention is a comment whose text does not name the App, as an edit can leave it.
	StartNoMention
	// StartCannotWrite is a comment whose writer may not write to the repository.
	StartCannotWrite
	// StartNotConnected is a comment whose writer's account no moor person linked.
	StartNotConnected
	// StartNotAsker is a comment whose writer's account another moor person than the one who asks linked.
	StartNotAsker
	// StartNotWaiting is a comment no mention waits on.
	StartNotWaiting
)

// MayStart is the one decision whether comment c starts a task for asker: for its first delivery, where the person its
// writer's account is linked to asks, and for a waiting mention a signed-in person asks to start. writer is that person,
// and linked false when nobody linked the account. c is the comment as its source gives it now.
func (c Comment) MayStart(writer Person, linked bool, asker Person) StartReason {
	switch {
	case c.heard() != StartMay:
		return c.heard()
	case !linked:
		return StartNotConnected
	case writer != asker:
		return StartNotAsker
	}
	return StartMay
}

// heard is why the comment reaches no task, linked or not, StartMay when it reaches one.
func (c Comment) heard() StartReason {
	switch {
	case c.Action != CommentCreated:
		return StartNotNew
	case c.Bot:
		return StartByBot
	case !c.Mentions:
		return StartNoMention
	case !c.CanWrite:
		return StartCannotWrite
	}
	return StartMay
}
