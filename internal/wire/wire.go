// Package wire holds the runner link messages shared by the portal and the runner.
package wire

import (
	"encoding/json"
	"fmt"
	"time"
)

// Proto is the link protocol version this build speaks. MinProto is the oldest a runner of this build falls back to
// when the portal speaks no newer. ProtoImages is the first that reads the images of task.start, ProtoWarm the
// first that reads its warm state and serves warm.build, and ProtoBox the first that serves box.stop and box.start.
// ProtoLazyBox is the first that reads TaskStart.LazyBox and BoxStart.Spec, and ProtoNamedBox the first that reads the
// Box names of box.start and box.stop. A peer decodes strictly, so a name goes only to a peer of ProtoNamedBox or newer.
// ProtoBoxExec is the first that serves box.exec, box.exec.wait and box.exec.kill, and ProtoPrefetch the first that
// reads TaskStart.Prefetch and its Repos. ProtoResultFiles is the first that serves result.scan and result.upload, and
// ProtoForgeClone the first that serves forge.clone. ProtoWarmSave is the first that serves warm.save and warm.check,
// ProtoBoxShell the first that serves box.shell, and ProtoBoxShellName the first that reads its Box name. ProtoHeldLines
// is the first that reads TaskStart.Held and TermSend.ID, answers TermSendReply.Waits and notes held lines typed in.
// ProtoHandover is the first that reads TaskStart.Handover. A peer decodes strictly, so a start of a task reopened after
// its containers were removed goes only to a runner of ProtoHandover or newer, and waits for one otherwise.
// ProtoSession is the first that serves session.scan and session.upload; the portal asks no older runner for a session.
// ProtoRestore is the first that reads TaskStart.Session; an older runner's start carries none and starts on the summary.
// ProtoExecWatch is the first that tells, on task.watch, each Box command that outlived its call: see ExecPart.
// ProtoRevive is the first that reads TaskStart.Revive; an older runner would remove the exited parts and make them anew.
// ProtoBoxScreen is the first that serves box.screen.
// ProtoPartRevive is the first that lists each part's FinishedAt and RevivedAt.
// ProtoBoxSleep is the first that serves box.sleep, answers BoxStartReply.Woke and tells RunnerReportReply.SwapFree.
// ProtoBoxSSH is the first that serves box.ssh, and ProtoHeldBox the first that serves box.make.
// ProtoClaim is the first that reads TaskStart.In, so a start in a held Box goes to no older runner: see TaskStart.Needs.
const (
	Proto             = ProtoClaim
	MinProto          = 1
	ProtoImages       = 2
	ProtoWarm         = 3
	ProtoBox          = 4
	ProtoLazyBox      = 5
	ProtoNamedBox     = 6
	ProtoBoxExec      = 7
	ProtoPrefetch     = 8
	ProtoResultFiles  = ProtoTypedPrompt + 1
	ProtoForgeClone   = ProtoResultFiles + 1
	ProtoWarmSave     = ProtoForgeClone + 1
	ProtoBoxShell     = ProtoWarmSave + 1
	ProtoBoxShellName = ProtoBoxShell + 1
	ProtoHeldLines    = ProtoBoxShellName + 1
	ProtoHandover     = ProtoHeldLines + 1
	ProtoSession      = ProtoHandover + 1
	ProtoRestore      = ProtoSession + 1
	ProtoExecWatch    = ProtoRestore + 1
	ProtoRevive       = ProtoExecWatch + 1
	ProtoBoxScreen    = ProtoRevive + 1
	ProtoPartRevive   = ProtoBoxScreen + 1
	ProtoBoxSleep     = ProtoPartRevive + 1
	ProtoBoxSSH       = ProtoBoxSleep + 1
	ProtoHeldBox      = ProtoBoxSSH + 1
	ProtoClaim        = ProtoHeldBox + 1
)

type Kind string

const (
	KindHello          Kind = "hello"
	KindChallenge      Kind = "challenge"
	KindProof          Kind = "proof"
	KindWelcome        Kind = "welcome"
	KindUpdateRequired Kind = "update_required"
	KindRefused        Kind = "refused"
	KindRelink         Kind = "relink"
	KindRunnerStatus   Kind = "runner.status"
	KindRunnerReport   Kind = "runner.report"
	KindTaskStart      Kind = "task.start"
	KindTaskWatch      Kind = "task.watch"
	KindBoxRecreate    Kind = "box.recreate"
	KindTaskStop       Kind = "task.stop"
	// KindBoxStop stops a done task's Box container and keeps its filesystem, and KindBoxStart starts it again.
	KindBoxStop  Kind = "box.stop"
	KindBoxStart Kind = "box.start"
	// KindBoxSleep pauses a Box and pushes its memory out to swap, keeping its processes; KindBoxStart wakes it as it was.
	KindBoxSleep Kind = "box.sleep"
	// KindBoxExec starts a command in a running Box, KindBoxExecWait waits a bounded time for it, KindBoxExecKill stops it.
	KindBoxExec     Kind = "box.exec"
	KindBoxExecWait Kind = "box.exec.wait"
	KindBoxExecKill Kind = "box.exec.kill"
	KindTaskRelease Kind = "task.release"
	KindTaskList    Kind = "task.list"
	KindTermAttach  Kind = "term.attach"
	// KindBoxShell opens a fresh shell in one of the launch's Boxes. After its reply the stream carries term.attach frames.
	KindBoxShell  Kind = "box.shell"
	KindBoxScreen Kind = "box.screen"
	KindTermRead  Kind = "term.read"
	KindTermSend  Kind = "term.send"
	KindWarmBuild Kind = "warm.build"
	// KindWarmRemove asks the runner to remove warm states by key, and to clear what a warm build that died left.
	KindWarmRemove Kind = "warm.remove"
	// KindWarmSave saves the state of a Prepare task's main Box right after setup ended well, and KindWarmCheck runs setup
	// again on the saved state. A runner before them answers unknown_op.
	KindWarmSave  Kind = "warm.save"
	KindWarmCheck Kind = "warm.check"
	KindUpdate    Kind = "update"
	// KindImages names the task images the portal runs now, for the runner to fetch before a task needs them and then to
	// remove the images it was named before that no container uses and no lock keeps. A body of ImagesOffer, answered at once.
	KindImages Kind = "images"
	// KindGitCacheList asks for the machine's git mirrors and KindGitCacheRemove for some to go. A runner before them
	// answers unknown_op, and a link that does is asked neither again.
	KindGitCacheList   Kind = "gitcache.list"
	KindGitCacheRemove Kind = "gitcache.remove"
	// KindResultScan lists the files a publish names on the desk's share, and KindResultUpload puts them in the blob store.
	KindResultScan   Kind = "result.scan"
	KindResultUpload Kind = "result.upload"
	// KindForgeClone checks a repository out beside the running session.
	KindForgeClone Kind = "forge.clone"
	// KindSessionScan lists the files of the agent's session, and KindSessionUpload puts them in the blob store.
	KindSessionScan   Kind = "session.scan"
	KindSessionUpload Kind = "session.upload"
)

// Code classifies a failure that crossed the link. A code is never renumbered and never reused.
type Code string

const (
	CodeUnknownOp  Code = "unknown_op"
	CodeBadRequest Code = "bad_request"
	CodeForbidden  Code = "forbidden"
	CodeBusy       Code = "busy"
	CodeDraining   Code = "draining"
	CodeCancelled  Code = "cancelled"
	CodeRefused    Code = "refused"
	CodeInternal   Code = "internal"
	// CodeWarmMissing answers a Box start whose warm state is not on the host.
	CodeWarmMissing Code = "warm_missing"
)

// Error is a failure the peer reported. errors.Is(err, &Error{Code: c}) matches on the code alone.
type Error struct {
	Code Code   `json:"code"`
	Msg  string `json:"msg"`
}

func (e *Error) Error() string { return fmt.Sprintf("%s: %s", e.Code, e.Msg) }

func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Code == e.Code
}

// TermFrame is the first byte of each frame on a term.attach stream after its opening frame.
type TermFrame byte

const (
	TermIn TermFrame = iota + 1
	TermOut
	TermResize
	TermExit
)

// Fence names one launch of a task: a job with an older run or gen is refused.
type Fence struct {
	Task string `json:"task"`
	Run  int64  `json:"run"`
	Gen  int64  `json:"gen"`
}

type Challenge struct {
	Nonce []byte `json:"nonce"`
}

type Proof struct {
	Sig []byte `json:"sig"`
}

// Welcome ends a handshake. Update names the build the runner should run, nil when it runs the portal's own or none is
// published, so the runner takes it before the link serves anything.
type Welcome struct {
	Proto  int     `json:"proto"`
	Gen    int64   `json:"gen"`
	Update *Update `json:"update,omitempty"`
}

type UpdateRequired struct {
	ServerProto int `json:"server_proto"`
	MinProto    int `json:"min_proto"`
}

// Update names the build a runner should run, its release tarball and the tarball's sha256 in hex. Signature is
// the release key's ed25519 signature over SumLine of the tarball, empty when the release has none.
type Update struct {
	Build     string `json:"build"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	Signature []byte `json:"signature,omitempty"`
}

type Refused struct {
	Reason string `json:"reason"`
}

type Relink struct{}

type RunnerStatus struct{}

type RunnerStatusReply struct {
	Build string `json:"build"`
	Proto int    `json:"proto"`
	Slots int    `json:"slots"`
	Tasks int    `json:"tasks"`
}

// ImagesReply answers the images op once they are pulled. Box is the content id of the Box image as the runner holds it,
// which warm state keys name it by, empty when the runner could not read it.
type ImagesReply struct {
	Box string `json:"box,omitempty"`
}

// Repo is a repository's host and its path there.
type Repo struct {
	Host string `json:"host"`
	Path string `json:"path"`
}

// Event is the integration event that started a task. Its parts are opaque to the link.
type Event struct {
	Source  string          `json:"source"`
	Group   string          `json:"group"`
	Rev     string          `json:"rev"`
	Context json.RawMessage `json:"context,omitempty"`
}

// Spec names the task spec that started a task, and the spec's file in the team's home.
type Spec struct {
	Name string `json:"name"`
	File string `json:"file"`
}

type TaskStart struct {
	Fence
	Repo         Repo       `json:"repo"`
	Ref          string     `json:"ref,omitempty"`
	Commit       string     `json:"commit"`
	Setup        string     `json:"setup,omitempty"`
	Prompt       string     `json:"prompt"`
	ReviewPrompt string     `json:"review_prompt,omitempty"`
	Skills       []string   `json:"skills"`
	Spec         *Spec      `json:"spec,omitempty"`
	Event        *Event     `json:"event,omitempty"`
	Harness      string     `json:"harness"`
	Warm         *WarmState `json:"warm,omitempty"`
	// WarmState is what a portal before ProtoWarm sends, always empty. It is read and dropped.
	WarmState     string          `json:"warm_state,omitempty"`
	BudgetSeconds int64           `json:"budget"`
	ModelToken    string          `json:"model_token"`
	Proxies       ProxyAccess     `json:"proxies"`
	BoxEnv        []EnvVar        `json:"box_env,omitempty"`
	DeskEnv       []EnvVar        `json:"desk_env,omitempty"`
	SecretRules   json.RawMessage `json:"secret_rules"`
	Images        *Images         `json:"images,omitempty"`
	// EtcHosts are the names the Box's /etc/hosts gets, for a start that makes the Box with the task.
	EtcHosts []EtcHost `json:"etc_hosts,omitempty"`
	// LazyBox asks for the task to start with no Box. A peer before ProtoLazyBox sends none, which starts the Box with the task.
	LazyBox bool `json:"lazy_box,omitempty"`
	// Prefetch starts the agent at once and brings each of Repos in beside it at /workspace/<name>. With it Repo,
	// Ref, Commit and Setup are unread, and an empty Repos starts the agent with no repository.
	Prefetch bool        `json:"prefetch,omitempty"`
	Repos    []RepoStart `json:"repos,omitempty"`
	// TypePrompt has the runner type Prompt once term.tools comes; without it the harness gets it as TASK_PROMPT.
	TypePrompt bool `json:"type_prompt,omitempty"`
	// Held are the lines people typed before the task started, which the runner types after the prompt once the agent
	// is ready, noting each by its id as it goes in.
	Held []HeldLine `json:"held,omitempty"`
	// Handover is the written summary of the conversation so far, sent when the task starts again after its containers
	// were removed. The runner writes it to the desk before the agent starts and types a line that names it in place of
	// the prompt.
	Handover string `json:"handover,omitempty"`
	// Session is the agent's saved session, sent beside Handover only to a runner of ProtoRestore or newer. The runner
	// puts it back before the agent starts, or drops it, notes why and starts on Handover alone.
	Session *SessionRestore `json:"session,omitempty"`
	// Revive starts the exited parts of the launch the host holds again as they were, and its session in them, which
	// resumes its own. It removes no part, makes none anew, and checks out, puts back and types nothing.
	Revive bool `json:"revive,omitempty"`
	// In is the fence of the held Box the task works in: the launch brings up the desk alone, on that Box's network and
	// work tree, and checks each repository out there at /workspace/<name>.
	In *Fence `json:"in,omitempty"`
}

// Needs is the oldest protocol whose runner reads every field s sets, zero when any runner does.
func (s TaskStart) Needs() int {
	if s.In != nil {
		return ProtoClaim
	}
	return 0
}

type TaskWatch struct{}

// SessionPart is the part of a task.watch line about the harness session, and SessionFinished its
// state once the harness exited.
const (
	SessionPart     = "session"
	SessionFinished = "finished"
)

// SessionDone and SessionIdle are the states herdr-core gives an agent that is not working: done once its turn ended.
// SessionWorking is the one it gives an agent on a turn, and SessionBlocked the one it gives an agent that shows a dialog
// or a prompt only a person can answer. A blocked line's Text is the screen's last lines. SessionError is the one it
// gives an agent whose turn failed, such as on a lost connection; its line's Text is the agent's reason.
// SessionLive is the one the runner gives a running session that has told no turn yet, as one whose harness tells none.
const (
	SessionLive    = "live"
	SessionDone    = "done"
	SessionIdle    = "idle"
	SessionWorking = "working"
	SessionBlocked = "blocked"
	SessionError   = "error"
)

// NotePart is the part of a task.watch line that carries a note, a step the runner took such as the desk coming up.
// The line's Text is the note as domain.NoteText makes it. A note is an edge, not a level, so the runner sends the
// notes of a launch again each time a watch opens and the portal keeps each once.
const NotePart = "note"

// ExecPart is the part of a task.watch line that tells a Box command that outlived the call that started it, the one
// Exec names. State is ExecRunning first, then one end: ExecEnded with Code its exit code (-1 when its
// record holds none), ExecKilled once a kill ended
// it with Code the code its shell gave, or ExecGone when its Box or its files went before it wrote a code. A command
// that ends inside its call has no line, and a line holds nothing of the command or its output. Every exec told, with
// its end once it ended, is a level until its task is removed, so each watch that opens gets them all again, as a
// link may drop after the write of an end: the portal keeps one end per exec. A portal before ProtoExecWatch passes
// the part over.
const ExecPart = "exec"

const (
	ExecRunning = "running"
	ExecEnded   = "ended"
	ExecKilled  = "killed"
	ExecGone    = "gone"
)

// WatchExec names exec N of the launch's Box, main for the task's main Box.
type WatchExec struct {
	Box string `json:"box"`
	N   int    `json:"n"`
}

type TaskWatchLine struct {
	Fence
	Part  string `json:"part"`
	State string `json:"state"`
	Code  int    `json:"code"`
	Text  string `json:"text,omitempty"`
	// Turn is how many times the session's agent stopped working, on a session line. An older runner sends none.
	Turn int64 `json:"turn,omitempty"`
	// Usage is what the session spent so far, read from its harness's transcript when a turn ends or the harness
	// exits. A harness with no transcript reader, or an older runner, sends none.
	Usage *Usage `json:"usage,omitempty"`
	// Transcript, on a line of Part TranscriptPart, is what the harness's own log told since the last such line. A
	// portal that does not know the part passes the line over.
	Transcript *Transcript `json:"transcript,omitempty"`
	// Exec, on a line of Part ExecPart, is the exec the line tells.
	Exec *WatchExec `json:"exec,omitempty"`
}

// TurnEnded says a session line tells the end of the agent's turn number Turn: done, idle, or failed with an error.
func (l TaskWatchLine) TurnEnded() bool {
	return l.Turn > 0 && (l.State == SessionDone || l.State == SessionIdle || l.State == SessionError)
}

type Usage struct {
	Steps  int    `json:"steps"`
	Tokens int64  `json:"tokens"`
	Model  string `json:"model,omitempty"`
}

type BoxRecreate struct {
	Fence
	HomeCommit string     `json:"home_commit"`
	Warm       *WarmState `json:"warm,omitempty"`
}

type TaskStop struct {
	Fence
}

// BoxStop and BoxStart name the launch whose Box is stopped or started. A launch older than the host's is left alone.
// Names are domain.BoxName Fields. A BoxStop with no name stops every Box of the launch, and one that names main only it.
type BoxStop struct {
	Fence
	Name string `json:"name,omitempty"`
}

type BoxStart struct {
	Fence
	Name string `json:"name,omitempty"`
	// Fresh makes a Box that does not exist yet from the Box image alone: no warm state and no setup.
	Fresh bool `json:"fresh,omitempty"`
	// EtcHosts are the names the Box's /etc/hosts gets each time it starts, made now or woken.
	EtcHosts []EtcHost `json:"etc_hosts,omitempty"`
	// Spec is what a Box that does not exist yet is made from. Without it the Box is one the task already has, stopped.
	Spec *BoxSpec `json:"spec,omitempty"`
	// In is the held Box the task works in: no Box is made, and Spec's setup line runs once in the work tree Spec.Dir
	// when the task's start checked that tree out there, which the reply's Started tells.
	In *Fence `json:"in,omitempty"`
}

// EtcHost is a name the Box resolves. Addr is an IP address, or "box" for the Box's own address.
type EtcHost struct {
	Name string `json:"name"`
	Addr string `json:"addr"`
}

// BoxSpec is what makes and sets up a task's Box. Dir, sent from ProtoPrefetch on, is its work tree below /workspace.
type BoxSpec struct {
	Repo    Repo        `json:"repo"`
	Ref     string      `json:"ref,omitempty"`
	Commit  string      `json:"commit"`
	Setup   string      `json:"setup,omitempty"`
	Proxies ProxyAccess `json:"proxies"`
	BoxEnv  []EnvVar    `json:"box_env,omitempty"`
	Images  *Images     `json:"images,omitempty"`
	Warm    *WarmState  `json:"warm,omitempty"`
	// EtcHosts are the names the Box's /etc/hosts gets each time it starts. A start of a Box not made yet carries them
	// in the BoxStart, and the runner copies them here; a TaskStart that makes the Box with the task carries them too.
	EtcHosts []EtcHost `json:"etc_hosts,omitempty"`
	Dir      string    `json:"dir,omitempty"`
	// Save says warm.save follows the setup line, which then runs only in a work tree nothing changed.
	Save bool `json:"save,omitempty"`
}

// BoxStartReply says whether the Box was stopped and is now running and answering exec. False means it already ran,
// or woke: Woke says it was asleep and runs as it was, with Started false.
// Created says the Box did not exist and was made from the Spec. CheckedOut is the detail of the checked-out note the
// start wrote, Commit the whole hash checked out, and SetupFailed the tail of the setup output when setup failed, all empty
// otherwise. PutBack names the saved files put back before a setup that worked; a failure names them in SetupFailed.
type BoxStartReply struct {
	Started     bool   `json:"started"`
	Woke        bool   `json:"woke,omitempty"`
	Created     bool   `json:"created,omitempty"`
	CheckedOut  string `json:"checked_out,omitempty"`
	Commit      string `json:"commit,omitempty"`
	SetupFailed string `json:"setup_failed,omitempty"`
	PutBack     string `json:"put_back,omitempty"`
}

// BoxAnswer is the portal's answer to a desk's box start, which both ends read. Reason says why a start failed,
// Restarted that the Box ran before in this task so its processes are gone, and SetupFailed is the tail of the setup
// line this start ran and saw fail. A 503 is a start cut short that carries on: the desk asks again. Name is the Box's
// domain.BoxName Field, Reach the ssh target the desk runs its commands on and Tree its work tree in the Box. PutBack
// is told as SetupFailed is. StateFailed is why a Prepare task's state is not offered, told on every start. Setup is
// how the setup of the Box's current run went, told on every start while it runs, as a caller that left a long start
// meanwhile may never have heard it.
type BoxAnswer struct {
	Name        string    `json:"name,omitempty"`
	Reach       string    `json:"reach,omitempty"`
	Tree        string    `json:"tree,omitempty"`
	Box         BoxResult `json:"box"`
	Reason      string    `json:"reason,omitempty"`
	Restarted   bool      `json:"restarted,omitempty"`
	SetupFailed string    `json:"setup_failed,omitempty"`
	PutBack     string    `json:"put_back,omitempty"`
	StateFailed string    `json:"state_failed,omitempty"`
	Setup       *BoxSetup `json:"setup,omitempty"`
}

// BoxSetup is how a Box's setup went: Took is the whole start, and Failed the tail of the output when it failed.
type BoxSetup struct {
	Took   time.Duration `json:"took"`
	Failed string        `json:"failed,omitempty"`
}

type BoxResult string

const (
	BoxStarted BoxResult = "started"
	BoxRunning BoxResult = "running"
	BoxFailed  BoxResult = "failed"
)

type TaskRelease struct {
	Task string `json:"task"`
}

type TaskList struct{}

type TaskListReply struct {
	Tasks []ListedTask `json:"tasks"`
}

type ListedTask struct {
	Fence
	Containers []string `json:"containers"`
	// Parts is empty from a runner before parts were listed, which says nothing of the task's containers.
	Parts   []ListedPart `json:"parts,omitempty"`
	Revived *Revived     `json:"revived,omitempty"`
}

type TermAttach struct {
	Task    string `json:"task"`
	Mode    string `json:"mode"`
	Cols    uint16 `json:"cols"`
	Rows    uint16 `json:"rows"`
	History int    `json:"history"`
}
