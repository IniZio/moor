package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// What Run can refuse.
var (
	// ErrBadLink is a Run whose text is not a link the spec's event source reads.
	ErrBadLink = errors.New("not a link the event source reads")
	// ErrBadRunInput is a Run of a spec that starts on a pull request or by hand whose text is neither a pull request
	// link nor a repository.
	ErrBadRunInput = errors.New("neither a pull request link nor a repository")
	// ErrNoSpec is a Run of a spec the team's home does not have, or whose file is broken.
	ErrNoSpec = errors.New("no such saved task")
	// ErrRunUnsupported is a Run the product does not start yet.
	ErrRunUnsupported = errors.New("this kind of Run is not built yet")
)

// NotAllowedError is an event or a Run on a repository that Settings does not list, or that the spec leaves out.
// BySpec is true when Settings lists it and the spec's own repositories are what refuse.
type NotAllowedError struct {
	Repo   Repo
	BySpec bool
}

func (e *NotAllowedError) Error() string {
	if e.BySpec {
		return fmt.Sprintf("repository %s is not under this saved task's repositories", e.Repo)
	}
	return fmt.Sprintf("repository %s is not allowed for this saved task", e.Repo)
}

// InboundEvent is one delivery of a source's webhook as it is stored. The source and the delivery id are its
// key, so a redelivery finds it and starts nothing. Outcome says what the portal did with it.
type InboundEvent struct {
	Source     EventSource
	DeliveryID string
	// Event is the source's own name for what happened, such as pull_request, and Action its kind.
	Event      string
	Action     string
	ReceivedAt time.Time
	Outcome    string
	// Body is the delivery as it came, which only its source's adapter reads, kept for a delivery stored before it is
	// read. Tries counts the passes that failed to read or route it.
	Body  []byte
	Tries int
}

// UnreadDelivery is the outcome of a delivery stored as it came and not read yet: a pass reads, routes and finishes it.
const UnreadDelivery = "stored: not read yet"

// ThreadKey names a conversation on a chat surface: the surface, such as slack, and its key there, Said.Thread.
type ThreadKey struct {
	Surface string
	Ref     string
}

// Occurrence is an event a source reported, read by that source's adapter into what the product needs.
// Event.Context and Incoming.Payload hold the same JSON, the fields the prompt templates and the screens read.
// Actor is the person behind it, such as the pull request's sender.
type Occurrence struct {
	Incoming Incoming
	Event    Event
	Actor    string
	// Ref and Commit are what the task checks out. Ref is fetched first, so a commit no branch holds, such as a
	// fork's, resolves. Both are empty for an event that names no commit: the task checks out the default branch.
	Ref    string
	Commit Commit
	// ByPerson tells that the event is about a person's work, such as a pull request a person opened. It is false for a
	// pull request a bot opened and for an event no one wrote, such as a schedule's.
	ByPerson bool
}

// Inbound is one webhook delivery after its adapter has checked and read it. Occurrence is nil when the
// adapter set the delivery aside, and Ignored then says why.
type Inbound struct {
	Source     EventSource
	DeliveryID string
	Event      string
	Action     string
	Occurrence *Occurrence
	Ignored    string
	// Comment is the comment a comment delivery carried, read whatever came of it; Ignored says why it reaches no task.
	Comment *Comment
	// Said is the line a chat message delivery carried, and Pick the repository a button press chose. At most one is
	// set, and neither when Ignored says why the delivery reaches no task.
	Said *Said
	Pick *Pick
}

// InboundResult is what the portal did with a delivery. Duplicate is true when the delivery id was seen
// before. Tasks are the tasks the delivery started, or the ones the first delivery of it had started.
type InboundResult struct {
	Duplicate bool
	Tasks     []TaskID
	Outcome   string
	// Card is what the author of a mention on a thread no task held is shown there, CardNone for any other delivery.
	Card StartCard
	// Delivery is the stored delivery a resumed mention took back, empty for any other result.
	Delivery string
	// Reason is why a mention started no task, for the caller to word: one waiting for its writer to connect, or a
	// resume refused. StartMay for any other result.
	Reason StartReason
}

// StartCard is what a mention that found no task on its thread shows its author there: that the task started, that
// they connect their account first, or that it did not start, whose reason stays in moor.
type StartCard int

const (
	CardNone StartCard = iota
	CardStarted
	CardConnect
	CardNotStarted
)

// EventText is what a source's adapter reads of an event for the screens. Verb is "opened" or "updated" for an
// event that came in as a webhook, and empty for one a person made with Run.
type EventText struct {
	Title   string
	Subject string
	Verb    string
	Actor   string
	URL     string
	// Starter is what started the task, as "Started by" reads it, such as "a schedule". Empty names the source.
	Starter string
}

// EventReader reads the events of one source for the screens.
type EventReader interface {
	ReadEvent(Event) (EventText, bool)
}

// EventReaders picks the reader of an event's source.
type EventReaders map[EventSource]EventReader

// Read reads an event with its source's reader, and gives false when the source has none or cannot read it.
func (r EventReaders) Read(ev Event) (EventText, bool) {
	reader, ok := r[ev.Source]
	if !ok {
		return EventText{}, false
	}
	return reader.ReadEvent(ev)
}

// AuthorReader is an event reader whose source knows who wrote the work an event is about, by their login there.
type AuthorReader interface {
	AuthorOf(Event) (string, bool)
}

// Author reads the login of the author of an event's work, and gives false when the source cannot say.
func (r EventReaders) Author(ev Event) (string, bool) {
	a, ok := r[ev.Source].(AuthorReader)
	if !ok {
		return "", false
	}
	return a.AuthorOf(ev)
}

// AnswerLinker is an event reader whose source can say where the answer it took went, so a screen links the
// comment without building the source's address itself.
type AnswerLinker interface {
	AnswerURL(Event, DeliveredData) (string, bool)
}

// AnswerURL links the answer a task delivered to its event, and gives false when the source has no reader or its
// reader cannot link answers.
func (r EventReaders) AnswerURL(ev Event, d DeliveredData) (string, bool) {
	linker, ok := r[ev.Source].(AnswerLinker)
	if !ok {
		return "", false
	}
	return linker.AnswerURL(ev, d)
}

// DeliveryTarget is a place an answer goes. Label is how a person names it, such as "pull request #90". Link is
// the address of an answer there, with AnswerIDMark for the answer's external id, empty when the source has none.
type DeliveryTarget struct {
	Kind  string
	Ref   string
	Label string
	Link  string
}

const AnswerIDMark = "{id}"

func (t DeliveryTarget) AnswerURL(externalID string) string {
	if t.Link == "" || externalID == "" {
		return ""
	}
	return strings.ReplaceAll(t.Link, AnswerIDMark, externalID)
}

// Section is what one task spec shows in a delivery: its newest task, that task's revision and the version
// shown, with the line, summary and page the version has. A task that failed with nothing published has a Failure
// in place of the version, and RunURL is the run page a failed task links.
type Section struct {
	Task    TaskID
	Rev     Revision
	Version int
	Line    string
	Summary string
	URL     string
	Failure string
	RunURL  string
	// Watch is the address of the task's Screen tab while the task lives and the tab shows, empty once it ended.
	Watch string
	// Pictures is the address each picture of the summary shows from in the answer, by its path in the result. A
	// picture it does not name shows as a link to the result page.
	Pictures map[string]string `json:",omitempty"`
	// Last is the last report delivered before a Failure, so a failed run never takes it out of the answer.
	Last *Section `json:",omitempty"`
}

// Over is the section as it replaces prior: a failure keeps the last report prior shows, and a report stands alone.
func (s Section) Over(prior Section) Section {
	prior.Watch = ""
	switch {
	case s.Failure == "":
	case prior.Failure == "" && prior.Version > 0:
		s.Last = &prior
	default:
		s.Last = prior.Last
	}
	return s
}

// Delivery is one place an answer goes, shared by the tasks of every spec that answers it. ExternalID names
// what the source made, such as a comment, and is empty until it exists.
type Delivery struct {
	Kind       string
	Ref        string
	ExternalID string
	Sections   map[SpecName]Section
	UpdatedAt  time.Time
}
