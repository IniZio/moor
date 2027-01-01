package domain

import (
	"cmp"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// AskKind is what an Ask wants from the person.
type AskKind string

const (
	AskQuestion AskKind = "question"
	// AskPropose offers a change. One of the team's home is on a branch of its own, which a person merges or drops on
	// its page, also after the task ended, and the agent never waits on it. One of a spec is open until a person
	// applies or drops it in moor, and moor types the decision to the agent as it types an answer.
	AskPropose AskKind = "propose"
	// AskSpecRevert offers to put a saved task spec back to the version before one that lost on the held-out set. It
	// is raised on the held-out run's candidate task once that task ended, and a person applies or drops it there.
	AskSpecRevert AskKind = "spec_revert"
)

// askRules are what sets a kind of ask apart. afterEnd: a person decides it after its task ended, so no agent waits
// on it or takes its decision. reverts: its Apply puts back a version already tried, so the version it saves starts no
// held-out run. proposal: only a person who decides answers it, which a question's answerer need not be.
type askRules struct{ afterEnd, reverts, proposal bool }

// askKinds holds the rules of each kind; a kind not listed keeps the zero rules.
var askKinds = map[AskKind]askRules{
	AskPropose:    {proposal: true},
	AskSpecRevert: {afterEnd: true, reverts: true, proposal: true},
}

// AfterEnd tells whether a person decides an ask of kind k after its task ended, with no agent to wait on it or to
// take its decision.
func (k AskKind) AfterEnd() bool { return askKinds[k].afterEnd }

// NeedsDecider tells whether only a person who decides (Person.Decides) answers an ask of kind k.
func (k AskKind) NeedsDecider() bool { return askKinds[k].proposal }

// Reverts tells whether the Apply of an ask of kind k puts back a version already tried, so the version it saves
// starts no held-out run.
func (k AskKind) Reverts() bool { return askKinds[k].reverts }

// Ask is a question the task's agent put to a person. Key is the agent's tool call, so asking again returns the same
// Ask. Answered is false until a person answers; the agent's session goes on with Answer as the call's result.
// Superseded is an open ask whose session died: its agent was relaunched and takes no answer to it. A proposal's
// Branch is the home's branch that holds the change, and Change is the page a person merges or drops it on.
type Ask struct {
	ID             int64
	Task           TaskID
	From           Person
	Key            string
	Kind           AskKind
	Text           string
	Options        []string
	Created        time.Time
	Answered       bool
	AnsweredAt     time.Time
	Answer         string
	By             Person
	Superseded     bool
	Branch, Change string
	// Spec is set on a proposal of the task's repository spec, which a person applies or drops here.
	Spec *SpecChange
	// SpecEdits stand in for Spec.Text on a proposal as it arrives: the portal applies them to the newest text of the
	// spec and keeps the result as Spec.Text, so a kept ask has none.
	SpecEdits []SpecEdit
	// Expires is when an unanswered ask ends unanswered, and is zero when nothing ends it.
	Expires time.Time
	// Delivery is how the answer reaches the agent; Undelivered says why typing it failed last.
	Delivery    AnswerDelivery
	Undelivered string
	// Decision is the sentence typed to the agent for a decided spec proposal, in place of its answer.
	Decision string
	// Line names the line said on a chat surface that gave the answer, empty for an answer given anywhere else.
	Line string
}

// AnswerDelivery is how an ask's answer reaches its agent. AnswerInCall, the empty one, is that of an ask with nothing
// typed: every proposal the propose tool opens until a person decides it, which makes the decision due while the task
// lives and leaves it empty once the task ended; a held-out revert; and an ask an older desk image put to the portal.
// The ask tool's answer is due to be typed into the agent's terminal once a person gives it, then delivered, or failed
// until a person sends it again.
type AnswerDelivery string

const (
	AnswerInCall      AnswerDelivery = ""
	AnswerDue         AnswerDelivery = "due"
	AnswerDelivered   AnswerDelivery = "delivered"
	AnswerUndelivered AnswerDelivery = "failed"
	// AnswerNotNeeded is the answer to an ask no agent takes, as its task ended before it was asked.
	AnswerNotNeeded AnswerDelivery = "none"
)

const (
	maxAnswerLine = 8 << 10
	answerCut     = " [cut: the answer runs longer]"
)

// AnswerPrefix starts the line that types ask id's answer, so the agent matches an answer to its ask.
func AnswerPrefix(id int64) string { return fmt.Sprintf("moor answer to ask %d:", id) }

// AnswerLine is the answer as the one line typed into the agent's terminal, as TypedLine makes it.
func (a Ask) AnswerLine() string {
	return AnswerPrefix(a.ID) + " " + TypedLine(cmp.Or(a.Decision, a.Answer))
}

// TypedLine is text as one line typed into the agent's terminal: each line break becomes ⏎, a tab a space, and other
// control characters go, since a break would send the line early and an escape would end the paste. A long text is cut.
func TypedLine(text string) string {
	text = strings.NewReplacer("\r\n", " ⏎ ", "\n", " ⏎ ", "\r", " ⏎ ", "\t", " ").Replace(strings.TrimSpace(text))
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
	if len(text) > maxAnswerLine {
		cut := maxAnswerLine
		for !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + answerCut
	}
	return text
}

// SpecChange is the whole new text of a spec an agent proposes, over version Base: its task's repository spec, or with
// File, its task's spec, the task spec file it started from or its own. A person applies it as version Base+1 or
// drops it; once the spec moved on past Base, Apply leaves it stale.
type SpecChange struct {
	File string
	Base int
	Text string
	// Repo is the repository whose settings a repository spec change changes when that is not its task's own: the link
	// of a repository to the channel of a thread that owns none. It is zero for every other change.
	Repo Repo
	// Reach is how Repo's settings are changed: the link moor writes, or the edits of a repository the thread holds.
	Reach ThreadReach
}

// Settings is whose repository settings c, a repository spec change, changes: the repository the proposal stored, or
// else t's own.
func (c SpecChange) Settings(t Task) SettingsRepo {
	if c.Repo.Complete() {
		return RepoSettings(c.Repo)
	}
	return t.SettingsRepo()
}

// Links tells whether c is the link of a repository to the channel of a thread that owns none.
func (c SpecChange) Links() bool { return c.Repo.Complete() && c.Reach != ReachHeld }

// SetsUp tells whether c is the edit of the setup of a repository the thread that proposed it holds through its link.
func (c SpecChange) SetsUp() bool { return c.Repo.Complete() && c.Reach == ReachHeld }

// SpecKind is the document a SpecChange proposes a version of.
type SpecKind string

const (
	// RepoSpecKind is a repository's settings, kept with no file.
	RepoSpecKind SpecKind = "repo_spec"
	// SavedTaskKind is a saved task, in a file under SavedSpecDir.
	SavedTaskKind SpecKind = "saved_task"
	// TaskSpecKind is the spec a task started with, in a file under OwnSpecDir.
	TaskSpecKind SpecKind = "task_spec"
	// SettingsKind is the organisation's settings, kept in the file SettingsDoc.
	SettingsKind SpecKind = "settings"
	// BoxKind is a Box's own lines, in a file under BoxSpecDir.
	BoxKind SpecKind = "box"
)

// SettingsDoc is the File of a SpecChange of the organisation settings. ValidSpecFile refuses it, so no saved task or
// task spec takes the name.
const SettingsDoc = "settings"

// NoSettings is why a portal with no organisation settings refuses a proposal of them, and a read of them.
const NoSettings = "this portal keeps no organisation settings"

// specKinds holds what sets a kind of document apart. taskSpec: a saved task's or a task's own spec, which a task's
// access follows and a task that ended can no longer take. read: the words of the call of propose that reads the
// document.
var specKinds = map[SpecKind]struct {
	taskSpec bool
	read     string
}{
	RepoSpecKind:  {read: "with no arguments"},
	SavedTaskKind: {taskSpec: true, read: "with no arguments"},
	TaskSpecKind:  {taskSpec: true, read: "with no arguments"},
	SettingsKind:  {read: "with target settings and no change"},
	BoxKind:       {read: "with target box and no change"},
}

// OfTaskSpec tells whether a document of kind k is a task spec: a saved task's, or the one a task started with.
func (k SpecKind) OfTaskSpec() bool { return specKinds[k].taskSpec }

// OnCard tells whether a proposal of a document of kind k is decided on a card in the Slack thread of its task, as well as
// on the task page: a repository's settings, a Box's lines or a task spec, not the organisation settings.
func (k SpecKind) OnCard() bool {
	return k == RepoSpecKind || k == BoxKind || k.OfTaskSpec()
}

// Kind tells which document c changes.
func (c SpecChange) Kind() SpecKind { return SpecKindOf(c.File) }

// SpecKindOf tells which document the file of a SpecChange names. It is the one place that reads a file to tell them
// apart.
func SpecKindOf(file string) SpecKind {
	switch {
	case file == "":
		return RepoSpecKind
	case file == SettingsDoc:
		return SettingsKind
	case strings.HasPrefix(file, OwnSpecDir):
		return TaskSpecKind
	case strings.HasPrefix(file, BoxSpecDir):
		return BoxKind
	}
	return SavedTaskKind
}

// SpecEdit is one change to a spec by key. Key is a dotted path of mapping keys, such as prompt or permissions.hosts.
// Value is the YAML text of the key's whole new value, which replaces what the key holds or adds the key; Remove drops
// the key instead. It gives one of the two.
type SpecEdit struct {
	Key    string
	Value  string
	Remove bool
}

// ApplyAnswer and DropAnswer settle a repository spec proposal. StaleAnswer is what Apply leaves when the spec moved
// on past the proposal's base: nothing saved.
const (
	ApplyAnswer = "Apply"
	DropAnswer  = "Drop"
	StaleAnswer = "Stale"
)

// RevertAnswer and KeepAnswer settle a held-out revert: the portal's proposal, on the task whose home change lost on
// the held-out set, to merge the revert on Branch. It has no forge page, so a person answers it here.
const (
	RevertAnswer = "Revert"
	KeepAnswer   = "Keep the change"
)

// Taskless tells whether the ask is a proposal of a saved task by a person's agent, which has no task and names From.
func (a Ask) Taskless() bool { return a.Task == "" && a.Spec != nil }

// Revert tells whether the ask is a held-out revert. Every proposal of an agent has its forge page.
func (a Ask) Revert() bool { return a.Kind == AskPropose && a.Change == "" && a.Spec == nil }

// Expired tells whether the ask ended unanswered by now.
func (a Ask) Expired(now time.Time) bool {
	return !a.Answered && !a.Expires.IsZero() && !now.Before(a.Expires)
}

// Open tells whether the agent still waits for the ask's answer: a question's, or a spec proposal's decision. It never
// waits on a change of the home.
func (a Ask) Open() bool {
	return !a.Kind.AfterEnd() && (a.Kind != AskPropose || a.Spec != nil) && !a.Answered && !a.Superseded
}

// readCall gives the words of the call of propose that reads the document the ask's proposal changes.
func (a Ask) readCall() string {
	if a.Spec == nil {
		return specKinds[RepoSpecKind].read
	}
	return specKinds[a.Spec.Kind()].read
}

// DocNoun names the document the ask's proposal changes, as DocNounOf says it.
func (a Ask) DocNoun() string {
	switch {
	case a.Spec == nil:
		return DocNounOf("")
	case a.Spec.Repo.Complete():
		return "the settings of " + a.Spec.Repo.String()
	}
	return DocNounOf(a.Spec.File)
}

// DocNounOf names the document the file of a SpecChange names, as every sentence an agent reads says it.
func DocNounOf(file string) string {
	switch SpecKindOf(file) {
	case TaskSpecKind:
		return "this task's stored prompt"
	case SavedTaskKind:
		return "saved task " + file
	case SettingsKind:
		return "the organisation settings"
	case BoxKind:
		return "this Box's lines"
	case RepoSpecKind:
	}
	return "this repository's settings"
}

// Decided is the sentence typed to the agent once a person answered its spec proposal: applied as version n, with
// what it lets the run reach, as reach says it, on a task spec, dropped, or stale with the document moved on to version n.
func (a Ask) Decided(answer string, n int, reach AppliedReach) string {
	switch answer {
	case DropAnswer:
		return "Dropped: a person dropped your proposal, so nothing changed."
	case StaleAnswer:
		return fmt.Sprintf("Not applied: %s moved on to v%d first, so nothing changed; call propose %s to read v%d and propose again.", a.DocNoun(), n, a.readCall(), n)
	}
	head := fmt.Sprintf("Applied: v%d of %s is saved", n, a.DocNoun())
	if a.Spec == nil || !a.Spec.Kind().OfTaskSpec() {
		return head + "."
	}
	return head + reach.said()
}

// ProposedFile is the new text of a file of the home, Path from its root, in a proposal.
type ProposedFile struct{ Path, Text string }
