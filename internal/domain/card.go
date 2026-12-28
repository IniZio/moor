package domain

// StatusPosting is how a thread's status reads while its claim holds no timestamp: a post in flight while the claim is
// young, one whose timestamp was lost once it is older than its post can take or kept as lost.
const StatusPosting = "posting"

// CardKind is what a chat surface shows after a route committed.
type CardKind uint8

const (
	// CardAsk asks the thread's starter which repository to start on.
	CardAsk CardKind = iota + 1
	// CardStatus is the status message of a task the thread started.
	CardStatus
	// CardNote is a note to one person, which nobody else in the channel reads.
	CardNote
)

// Card is what a route asks a chat surface to show once its transaction committed. Thread says where, and every card of
// a thread edits the one message the thread keeps for its status. Only the fields of its Kind are set.
type Card struct {
	Kind   CardKind
	Thread ThreadKey
	// Starter is how the surface shows the thread's starter, such as Kai.
	Starter string
	// Choices are the repositories to pick among, empty for every repository the organisation allows.
	Choices []Repo
	Task    TaskID
	// Who is the person's id on the surface a note is for, and Text what it says.
	Who  string
	Text string
	// Key is the agent key a refused start lacks, so the note can say where to add it.
	Key string
	// Refusal is why moor takes no request from the note's person, so the note tells them as SaidRefusedNote does, and Text
	// says nothing of it.
	Refusal string
}
