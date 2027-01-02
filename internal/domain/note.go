package domain

import (
	"strconv"
	"strings"
	"time"
)

// The phases a note row names. A note's text is its phase, or its phase, ": " and a detail, such as
// "checked out: main at 5f0e2b1". The Run page reads the steps of Set up and Review from them.
const (
	PhaseDesk     = "desk up"
	PhaseBox      = "box up"
	PhaseSettings = "settings applied"
	PhaseCheckout = "checked out"
	// PhaseCheckoutFailed is a checkout beside the session that failed, with the repository and git's reason.
	PhaseCheckoutFailed = "checkout failed"
	// PhaseSetup is the repository's setup line having run. Its detail is the line, then the tail of its output.
	PhaseSetup = "setup ran"
	// PhaseSetupRunning is the setup line under way: the line, then the tail of its output so far, sent again as it changes.
	PhaseSetupRunning = "setup running"
	// PhaseSetupFailed ends a setup line that failed: the line, then the tail of its output. The Box stays up.
	PhaseSetupFailed = "setup failed"
	PhasePrompt      = "prompt sent"
	// PhaseSkills says which skills the desk got when they are not those of the task's home commit.
	PhaseSkills = "skills"
	PhaseReview = "review sent"
	// ReviewAgain details the note of a review prompt typed a second time, as no turn started on the first.
	ReviewAgain        = "again"
	PhaseReviewStarted = "review started"
	// PhasePulling says an image the task needs is missing on the machine and its pull has begun, so a person waiting on
	// the start sees why. PhasePulled follows it with the time taken.
	PhasePulling = "pulling image"
	// PhasePulled says an image was pulled for the task's containers, and how long it took, such as "box:rv in 12.3s".
	// Only an image that was missing on the machine has one.
	PhasePulled = "image pulled"
	// PhaseStarted says the task's containers were created and started. The Box and the desk being ready follow as
	// PhaseBox and PhaseDesk.
	PhaseStarted = "containers started"
	// PhaseSkillsPlaced says which team skills the desk was given and at which home commit, or why it got none. A line
	// lists the repository's own skills, and one says which of them replace a team skill. A last line names the skills
	// the home holds that were left out, with the reason.
	PhaseSkillsPlaced = "skills placed"
	// PhaseReleased says the keep window of a finished task ended and its containers were released.
	PhaseReleased = "containers released"
	// PhaseWarm says which warm state the Box starts from, or why it starts cold, as domain.WarmPick's line.
	PhaseWarm = "warm state"
	// PhaseMemory says whether the Box's memory guard is on, with the memory its commands may use, or why it is off.
	PhaseMemory = "memory guard"
	// PhaseBoxStopped says the Box of a done task was stopped, its filesystem kept, and PhaseBoxStarting that a steer is
	// starting it again. Each detail is the time, so every stop and start has its own note.
	PhaseBoxStopped  = "box stopped"
	PhaseBoxStarting = "box starting"
	// PhaseBoxAsleep says the Boxes of a task fell asleep with their memory kept; the newest row's time is when.
	PhaseBoxAsleep = "box asleep"
	// PhaseInput says a person sent input to a done task. A working line heard after it, before the task moves again,
	// is the agent's turn on that input and reopens the task; one with no input since the task was done is the old
	// turn's, and leaves it done.
	PhaseInput = "input sent"
	// PhaseTurn says the agent stopped working for the time its detail counts, which the session told, then the agent's
	// reason for a turn that failed.
	PhaseTurn = "turn ended"
	// PhaseWorking says the agent of a delivering task began a turn after the one that ended.
	PhaseWorking = "agent working"
	// PhaseResumed says a runner that restarted while the task was starting carried its start on from what the Box held.
	PhaseResumed = "start resumed"
	// PhaseModelLimit says the model host refused for its usage limit. Its detail is "<host> until <RFC3339>", or
	// "cleared" once an answer comes through again.
	PhaseModelLimit = "model limit"
	// PhaseNeedsPerson says the agent shows a dialog or a prompt only a person can answer. Its detail is the screen's
	// last lines, or "cleared" once the agent is ready again.
	PhaseNeedsPerson = "needs a person"
	// PhaseRepoSpec says which version of its repository's spec the task's Box policy merged, as "v<N> <sum>" like the
	// lock's repo_spec, noted when it changes.
	PhaseRepoSpec = "repository settings"
	// PhaseGitCache says how the checkout used the repository's mirror on the machine. Its detail is GitCacheUse.Detail.
	PhaseGitCache = "git cache"
	// PhaseLowMemory says a machine with a free slot did not take the queued task, as its host is short of memory.
	PhaseLowMemory = "queued for memory"
	// PhaseLowCPU says a machine with a free slot did not take the queued task, as its host has too few free processors.
	PhaseLowCPU = "queued for processors"
	// PhaseQueuedForRunner says a machine with a free slot did not take the queued task, as its runner cannot lay out
	// the work trees the task's start record keeps.
	PhaseQueuedForRunner = "queued for a newer runner"
	// PhaseQueuedForMachine says another machine left the queued task, which prepares the machine its detail names.
	PhaseQueuedForMachine = "queued for its host"
	// PhaseQueuedBehind says a task that another task started waits for the run of the same saved task on the same
	// repository that was made before it. Its detail is that saved task's name and the run's number.
	PhaseQueuedBehind = "queued behind"
	// PhaseCheckFailed says the check on the task's commit could not be made or changed, with GitHub's reason. A task
	// has at most one, since the check is a side show that never holds the task or its comment.
	PhaseCheckFailed = "check failed"
	// PhasePicturesFailed says the pictures of the task's summary could not be stored where its answer shows them, and
	// why. The answer shows them as links instead.
	PhasePicturesFailed = "pictures not shown"
	// PhaseSlackFailed says the post of the ended task to its repository's Slack channel failed, and why. A task has at
	// most one, since its end is announced once.
	PhaseSlackFailed = "Slack not posted"
	// PhaseTaskStarted says the task started another, by its detail: its number and the saved task's name.
	PhaseTaskStarted = "started task"
	// PhaseNamed says a thread's agent named or renamed one of its tasks, and PhaseNamedDone that it finished one. Each
	// detail is the task's number and title.
	PhaseNamed     = "task named"
	PhaseNamedDone = "task done"
	// PhaseTaskRefused says the task asked to start a task and was refused. Its detail is RefusedStartDetail: the name it
	// asked for, then the reason.
	PhaseTaskRefused = "task start refused"
	// PhaseReplyFailed says a reply to a person who wrote outside moor was not posted, and the task went on. Its detail is
	// ReplyFailedDetail: the mention's line id, then the sentence a person reads.
	PhaseReplyFailed = "reply not posted"
	// PhaseLineOut says the runner typed in a line a person typed that it held. Its detail is the line's MessageData.ID.
	PhaseLineOut = "line out"
	// PhaseParked says a task that waited for a person gave up its machine slot, and PhaseSlotBack that it has one again.
	// Each detail is the time, so every one has its own note.
	PhaseParked   = "slot given up"
	PhaseSlotBack = "slot back"
	// PhaseReopened says a person's line put an ended task whose containers were gone back in the queue. Its detail is
	// the person.
	PhaseReopened = "reopened"
	// PhaseSessionNotSaved says, once per task, why the agent's session was not saved before its containers went.
	PhaseSessionNotSaved = "session not saved"
	// PhaseSessionResume says a reopened task's start carries the agent's saved session. Its detail is the time the
	// session was saved, as RFC 3339.
	PhaseSessionResume = "session resume"
	// PhaseSessionNotResumed says the start of a reopened task put no saved session back, and why, as UnresumedWords
	// gives it. The agent starts on the written summary.
	PhaseSessionNotResumed = "session not resumed"
	// PhaseRevived says moor started the exited containers of a task with a session again as they were, after its
	// machine restarted. Its detail is RevivedWords, and its time is when the revive went in.
	PhaseRevived = "revived"
	// PhaseMoved says the runner made again a Box pod the cluster took. Its detail is MovedDetail.
	PhaseMoved = "box moved"
	// PhaseOutOfMemory says the kernel stopped a command in a Box for memory. Its detail is the sentence a person reads.
	PhaseOutOfMemory = "out of memory"
	// PhaseDisk says a Box's disk grew, reached its limit or could not grow, by DiskGrew, DiskFull or DiskRefused.
	PhaseDisk = "disk"
)

// boxNotes open the sentence of each note that tells what happened to a running Box, whatever works in it.
var boxNotes = map[string]string{
	PhaseMoved:       "Moved to another node; ",
	PhaseOutOfMemory: "Out of memory: ",
	PhaseDisk:        "Disk ",
}

// BoxNotes are the phases of the notes a Box keeps, in the order its row tells them.
var BoxNotes = []string{PhaseMoved, PhaseOutOfMemory, PhaseDisk}

// BoxNote is the newest note of its phase a held Box has.
type BoxNote struct {
	Detail string    `json:"detail"`
	At     time.Time `json:"at"`
}

// BoxNoteWords is the sentence a person reads of a note among BoxNotes.
func BoxNoteWords(phase, detail string) string { return boxNotes[phase] + detail + "." }

func DiskGrew(size int64) string { return "grew to " + diskSize(size) }

func DiskFull(limit, below int64) string {
	return "reached its " + diskSize(limit) + " limit with under " + diskSize(below) + " free"
}

func DiskRefused(size int64, reason string) string {
	return "could not grow to " + diskSize(size) + ": " + strings.TrimRight(strings.Join(strings.Fields(reason), " "), ".")
}

func diskSize(b int64) string { return strings.Replace(Size(b), ".0 ", " ", 1) }

// MovedDetail says whether the pod's VM restored its processes, and why not when the pod said.
func MovedDetail(restored bool, reason string) string {
	switch {
	case restored:
		return "processes kept"
	case reason == "":
		return "processes restarted"
	}
	return "processes restarted: " + reason
}

// ReasonAnsweredInSession is why a reopened task went back to done: its agent's turn ended with nothing published.
const ReasonAnsweredInSession = "answered in the session; no new version"

// ReasonReviewedInSession is why a task whose first version waited for its review moved on with that version: the
// agent's review turn ended with no new version.
const ReasonReviewedInSession = "reviewed in the session; no new version"

// ReasonAnsweredNewOutput is why a reopened task went back to done when its agent's turn published a new version of an
// output that is not the main one, and none of the main one.
const ReasonAnsweredNewOutput = "answered in the session; new version of another output"

// ReasonStopped is why a task a person stopped with Stop went to cancelled. A task cancelled for another reason, such
// as a machine revoked under a queued Prepare task, has its own.
const ReasonStopped = "cancelled"

// ReasonMachineRevoked is why a task ended when a person revoked its machine: failed when it had started there, and
// cancelled when it was a Prepare task still queued for that machine.
const ReasonMachineRevoked = "host revoked"

// ReasonMachineRevokedBefore is what ReasonMachineRevoked said before moor said host, which tasks that ended earlier,
// and a portal copy that has not rolled yet, still store.
const ReasonMachineRevokedBefore = "machine revoked"

// ReasonBoxImageChanged is why a Prepare task was cancelled: a new Box image came before its setup ended, so the state it
// would save serves no task.
const ReasonBoxImageChanged = "Box image changed"

// ReasonIdleDone is why a free-prompt task went to done on its first run: its agent's turn ended cleanly with nothing
// published, and it did not work again for IdleDone.
const ReasonIdleDone = "answered in the session, nothing published for 30 min"

// ReasonIdle is why a threaded task waits: its agent's turn ended, and a message wakes it.
const ReasonIdle = "turn ended, idle until a message"

// ReasonWoken is why an idle threaded task runs again.
const ReasonWoken = "a message woke it"

// ReasonWorking is why an idle threaded task runs again with no message: its agent works, as the runner reports or a
// publish shows.
const ReasonWorking = "its agent works again"

// ReasonWokenSlotBack is why an idle threaded task a message woke after it gave up its slot runs again.
const ReasonWokenSlotBack = "woken by a message, and its host has a slot for it again"

// ReasonNoTurn is why a thread's task a message ran is idle again: its runner reported no turn within TurnBeginsWithin.
const ReasonNoTurn = "no turn began after the last message"

// ReasonIdleEnded is why a threaded task went to done: nobody wrote to it for IdleEnd.
const ReasonIdleEnded = "idle for 24 hours with no message"

// NoteText joins a phase and its detail into the text of a note.
func NoteText(phase, detail string) string {
	if detail == "" {
		return phase
	}
	return phase + ": " + detail
}

// RefusedStartDetail is the detail of a PhaseTaskRefused note: the saved task's name the task asked for, quoted, then ": "
// and the reason. An empty name is left out, so the detail is the reason alone, as notes were before the name was kept.
func RefusedStartDetail(asked, reason string) string {
	if asked == "" {
		return reason
	}
	return strconv.Quote(asked) + ": " + reason
}

// ReadRefusedStart splits the detail of a PhaseTaskRefused note into the saved task's name the task asked for and the
// reason. A detail that does not open with a quoted name is all reason, with no name.
func ReadRefusedStart(detail string) (asked, reason string) {
	quoted, err := strconv.QuotedPrefix(detail)
	if err != nil {
		return "", detail
	}
	rest, ok := strings.CutPrefix(detail[len(quoted):], ": ")
	if !ok {
		return "", detail
	}
	asked, err = strconv.Unquote(quoted)
	if err != nil {
		return "", detail
	}
	return asked, rest
}

// NotePhase splits the text of a note into its phase and detail. A text with no detail has an empty one.
func NotePhase(text string) (phase, detail string) {
	phase, detail, _ = strings.Cut(text, ": ")
	return phase, detail
}
