package runner

import (
	"context"
	"io"
	"syscall"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// Held is one task as the host's container labels show it. It is everything the runner knows
// about a task across a restart: the fence of its newest launch and its parts.
type Held struct {
	Fence wire.Fence
	Parts []Part
}

// Part is one container of a task. Name is the part, such as box or desk. State is the host's
// word for the container, such as running or exited, or Missing when the host has no container for the part.
type Part struct {
	Name       string
	Container  string
	State      string
	ExitCode   int
	FinishedAt time.Time
}

// Missing is the state of a part the host has no container for.
const Missing = wire.PartMissing

// Box is what Up needs for one launch: the fence, and how the task's proxies reach the portal.
type Box struct {
	Fence wire.Fence
	// Name is the Box this Up makes or converges, empty for the task's main one. A named Box leaves the task's other
	// parts as they are.
	Name domain.BoxName
	// Fresh makes the Box from the Box image alone, whatever Warm says.
	Fresh   bool
	Proxies wire.ProxyAccess
	Env     []wire.EnvVar
	// Images are the ones the portal named for this launch. An empty one is the runner's own.
	Images wire.Images
	// Warm, when set, is the warm state the Box starts from in place of the Box image.
	Warm *wire.WarmState
	// EtcHosts are the names the Box resolves, written each time it starts.
	EtcHosts []wire.EtcHost
	Save     bool
	// Note is told each step of Up as it happens, as a phase of domain's notes and its detail. Up may call it again
	// for a step a repeated start finds done.
	Note func(phase, detail string)
	// NoBox brings up every part but the Box. An Up without it later adds the Box and leaves the rest as it is.
	NoBox bool
	// Revive starts each part that is not running again as it was, and makes and removes none: a part that is gone or
	// will not start fails the Up, named in its error.
	Revive bool
	// Held brings up a Box a person holds: its Box proxy, relay and Box, with no desk.
	Held bool
	// In is the task of the held Box the launch works in: Up brings up the desk and its proxy alone, attached to that Box.
	In string
}

// Checkout is what a task's Box checks out into its work tree. URL is the repository's clone URL and Host its
// forge's host name. Ref, when set, is fetched first, so a commit no branch holds, such as a fork's, resolves. An
// empty Commit is the tip of the default branch.
type Checkout struct {
	Task string
	// Box is the Box the checkout runs in, empty for the main one. All of a task's Boxes share one work tree.
	Box    domain.BoxName
	URL    string
	Host   string
	Ref    string
	Commit string
	// Dir is the work tree's directory below /workspace, empty for /workspace itself.
	Dir string
	// Reader, when set, checks out before the task has a Box, into the work tree its Box later mounts.
	Reader *Reader
	// Guard refuses a directory that holds anything moor did not check out, and leaves it as it is.
	Guard bool
	// Git is the identity the work tree's own git config gets, as the task's start says.
	Git wire.GitIdentity
}

// Reader is the launch a checkout before the Box is for, and the images it names: the checkout runs in the Box image.
// Mirror, when set, is the repository whose mirror on this machine the checkout borrows from, and MirrorBound the most
// it may then fetch from the forge before the mirror counts as broken; zero turns that rule off.
type Reader struct {
	Fence       wire.Fence
	Images      wire.Images
	Mirror      domain.Repo
	MirrorBound int64
}

// CheckedOut is what a checkout gives: what it checked out, such as "main at 5f0e2b19c4d7", its whole hash, and how a
// reader checkout used the mirror, zero when it had none. Kept says it found the work tree moor checked out before, with a setup line ended in it.
type CheckedOut struct {
	What   string
	Head   string
	Mirror domain.MirrorCheckout
	Kept   bool
}

// GitCache is how the runner uses the mirror of a task's repository on this machine. Wait bounds the time a start
// waits behind another start's fill of the same mirror; zero waits as long as the start.
type GitCache struct {
	Limits domain.GitCacheLimits
	Wait   time.Duration
}

// GitCacheFill asks for the mirror of Repo to be filled or refreshed from URL through the Box egress proxy of the
// launch Fence, so the forge sees that task's credential.
type GitCacheFill struct {
	Fence    wire.Fence
	Images   wire.Images
	Repo     domain.Repo
	URL      string
	GitCache GitCache
}

// GitCacheRemoval is what a removal of mirrors did: the repositories whose mirror went, and those a container mounts.
type GitCacheRemoval struct {
	Gone, Busy []domain.Repo
}

// GitMirror is one mirror on this machine. Busy says a container mounts it, so a removal now would keep it.
type GitMirror struct {
	Row  domain.MirrorRow
	Busy bool
}

// Setup is the command line a task's Box runs in the work tree once the repository is checked out.
type Setup struct {
	Task string
	// Box is the Box the line runs in, empty for the main one.
	Box  domain.BoxName
	Line string
	// Dir is the work tree's directory below /workspace the line runs in, empty for /workspace itself.
	Dir   string
	Clean bool
}

// SetupDone is how a setup line that worked ended: the line that names the saved files put back before it, and the tail
// of its output.
type SetupDone struct{ PutBack, Output string }

type WarmCheck struct {
	wire.WarmCheck
	URL      string
	GitCache GitCache
}

// Place asks for Files at Commit, the default branch's tip when empty, from the mirror of Repo into /workspace/<Dir>.
type Place struct {
	Fence  wire.Fence
	Images wire.Images
	Repo   domain.Repo
	Dir    string
	Commit string
	Files  []string
}

type WarmBuild struct {
	wire.WarmBuild
	URL      string
	GitCache GitCache
}

// WarmBuilt is the state a warm build made and how its checkout used the repository's mirror, which a failed build
// gives too.
type WarmBuilt struct {
	State    wire.WarmState
	GitCache domain.GitCacheUse
}

// NoteTeller is a Host that tells notes outside any call, such as a Box pod its cluster moved.
type NoteTeller interface {
	TellNotes(tell func(f wire.Fence, phase, detail string))
}

// Lookuper is a Host that finds one task with less work than a whole listing. A task it does not give may still be in List.
type Lookuper interface {
	Lookup(ctx context.Context, task string) ([]Held, error)
}

// Host starts, finds and removes the containers of tasks. Up and Down converge, so a repeat is
// safe. Down of a task the host does not have succeeds. Checkout converges too: a work tree checked out before
// is kept as it is. It gives what was checked out, such as "main at 5f0e2b19c4d7", the first time and every time after.
// Setup converges the same way: a line that worked is not run again, and gives the tail of its output each time. A
// line still running from an earlier call, even of an earlier process, is joined, never started twice. While it runs
// Setup tells the last lines of its output each time they changed. A line that failed gives its output tail as the
// error, and the next call runs it afresh.
type Host interface {
	Up(ctx context.Context, b Box) error
	Checkout(ctx context.Context, c Checkout) (CheckedOut, error)
	// FillGitCache fills or refreshes the mirror of a task's repository. A fill that fails gives a not-used outcome
	// with git's reason; the error is for a request that names no task or repository.
	FillGitCache(ctx context.Context, f GitCacheFill) (domain.GitCacheUse, error)
	// RemoveGitCache removes the mirrors of the repositories, except one a container mounts, which it names as busy.
	RemoveGitCache(ctx context.Context, repos []domain.Repo) (GitCacheRemoval, error)
	ListGitCache(ctx context.Context) ([]GitMirror, error)
	// Place writes the files the mirror holds and lists them for the desk's harness to import. It gives the commit.
	Place(ctx context.Context, p Place) (string, error)
	Setup(ctx context.Context, s Setup, tail func(output string)) (SetupDone, error)
	Down(ctx context.Context, f wire.Fence) error
	// StopBox stops the task's named Box container and keeps it, its filesystem and volumes; a Box asleep is woken first.
	// StartBox starts a stopped one, or wakes a sleeping one, and returns once it answers exec. Both leave a Box already so as it is.
	StopBox(ctx context.Context, f wire.Fence, name domain.BoxName) error
	// StartBox writes hosts into /etc/hosts, which Docker rewrites at each start, and tells note the rows of the start.
	StartBox(ctx context.Context, f wire.Fence, name domain.BoxName, hosts []wire.EtcHost, note func(phase, detail string)) (domain.BoxStart, error)
	// SleepBox pauses the task's named running Box and pushes its memory out to swap, and gives what it still holds.
	SleepBox(ctx context.Context, f wire.Fence, name domain.BoxName) (Slept, error)
	// StartExec starts command in the task's running Box as the agent's shell commands run, detached, and returns at once
	// with its number, which making its command file picks: see domain.Exec. A token that already started an exec in the
	// Box starts nothing and gives that exec's number.
	StartExec(ctx context.Context, task string, box domain.BoxName, dir, command, token string) (int, error)
	LookExec(ctx context.Context, task string, box domain.BoxName, n int) (ExecLook, error)
	// LookExecs is how the execs of the Box named in only stand, by number, in one look, or every exec with a command
	// file when none is named. One the look could not read is left out, and looked at alone with LookExec.
	LookExecs(ctx context.Context, task string, box domain.BoxName, only ...int) (map[int]ExecLook, error)
	// ReadExec gives at most size bytes of exec n's log from off.
	ReadExec(ctx context.Context, task string, box domain.BoxName, n int, off, size int64) (string, error)
	// ShareFiles lists the regular files at path on the task's desk share, as wire.ResultScan asks. A path that is not
	// below /share or names nothing is refused with domain.ErrRefused and says why.
	ShareFiles(ctx context.Context, task, path string) (wire.ResultScanned, error)
	// OpenShare reads the regular file at path below /share on the task's desk.
	OpenShare(ctx context.Context, task, path string) (io.ReadCloser, error)
	// ClearShare empties the share of the task's Boxes but for the records of their commands (domain.ExecDir), which
	// commands still running in a Box write to.
	ClearShare(ctx context.Context, task string) error
	// DeskFiles lists the files below dir (~ the desk user's home) matching the glob; OpenDesk reads one, refusing escapes.
	DeskFiles(ctx context.Context, task, dir, pattern string) ([]wire.SharedFile, error)
	OpenDesk(ctx context.Context, task, dir, path string) (io.ReadCloser, error)
	// PutDesk writes body to the file at path below dir on the desk, the folders between made, refusing a path that
	// leaves dir or passes a link.
	PutDesk(ctx context.Context, task, dir, path string, body []byte) error
	// SignalExec sends sig to the process group exec n recorded at its start, unless the exec ended or its group is gone.
	SignalExec(ctx context.Context, task string, box domain.BoxName, n int, sig syscall.Signal) error
	// Shell starts a login shell in the task's running Box under a terminal of size s. Closing it ends the shell.
	Shell(ctx context.Context, task string, box domain.BoxName, s wire.Size) (TTY, error)
	// Screen opens a viewer on the display of the task's running Box, passing its input on only when steer. Closing it
	// ends the viewer in the Box.
	Screen(ctx context.Context, task string, box domain.BoxName, steer bool) (io.ReadWriteCloser, error)
	// SSH joins a stream to the SSH server of the task's running Box once key is among its authorised keys, adding it
	// when absent. Closing it ends the connection. With resume it joins the Box's ssh relay instead, whose session
	// outlives the stream, or the SSH server as without it when no relay runs there.
	SSH(ctx context.Context, task string, box domain.BoxName, key string, resume bool) (io.ReadWriteCloser, error)
	List(ctx context.Context) ([]Held, error)
	// Pull makes the images present, which pulls the missing ones. An image a task start is waiting on is pulled once
	// for both, and an error names the image that failed.
	Pull(ctx context.Context, im wire.Images) error
	// BoxContent is the content id of the Box image im names, the same for every tag of the same image.
	BoxContent(ctx context.Context, im wire.Images) (string, error)
	// RemoveOldImages removes images named before and not now that no container uses and keep does not name.
	RemoveOldImages(ctx context.Context, im wire.Images, keep []string) ([]RemovedImage, error)
	StartedOn(ctx context.Context, im wire.Images, harness string) (StartedOn, error)
	// Usage is what the task's session spent so far, read from the transcript of the harness, and nil for a
	// harness whose transcript no reader reads.
	Usage(ctx context.Context, task, harness string) (*domain.Usage, error)
	// Transcript is the reader of the task's harness's log, kept for as long as the harness is the same, and nil for a
	// harness whose log no reader reads.
	Transcript(task, harness string) TranscriptTail
	// BuildWarm builds one warm state at a time. A ready key gives it at once, and a failure changes no other state.
	BuildWarm(ctx context.Context, b WarmBuild) (WarmBuilt, error)
	// SaveWarm saves the launch's running main Box as a state and starts it again, whatever an earlier call left. A failed
	// save leaves no state.
	SaveWarm(ctx context.Context, s wire.WarmSave) (wire.WarmState, error)
	// CheckWarm runs the setup line in a Box of its own from a saved state, and removes the state unless the line worked
	// or ctx ended.
	CheckWarm(ctx context.Context, c WarmCheck) (wire.WarmCheckReply, error)
	// RemoveWarm removes the warm states of the keys, image and golden volume each, except one a container still
	// uses, which it names as busy, and one it failed to remove, which it names as failed with the error. It also clears
	// what a warm build that died left. A repeat removes nothing more.
	RemoveWarm(ctx context.Context, keys []string) (wire.WarmRemoveReply, error)
	// RemoveUnrecorded removes the warm state of every key not in known once it is older than domain.WarmKeepUnused and no
	// container uses it, and names those that went. It removes nothing while a warm build or save runs.
	RemoveUnrecorded(ctx context.Context, known []string) ([]wire.WarmGone, error)
	// Resumed records in the Box that a start of f carries on after a runner restart, and gives how many times it did.
	Resumed(ctx context.Context, f wire.Fence) (int, error)
}

// Slept is what a sleeping Box still holds, in bytes, in memory and in swap.
type Slept struct{ Memory, Swap uint64 }

// ExecLook is how an exec stands, with Code its exit code once it ended, and Bytes the size of its log.
type ExecLook struct {
	State  domain.ExecState
	Code   int
	Bytes  int64
	Memory int64
	// Ran is how long the command ran, by the times of its own files; 0 when they do not say.
	Ran time.Duration
}

// StartedOn is what a task started on that only the host knows.
type StartedOn struct{ BoxImage, Harness string }

// RemovedImage is an old task image the host removed, with the bytes the host gives for it.
type RemovedImage struct {
	Image string
	Bytes int64
}

// SessionState is what the harness session of a task last reported. State is finished once the
// harness exited, with Code its exit code. Before that it is the session's status, or live. Turn counts the
// times the agent stopped working.
type SessionState struct {
	// Launch is the launch of the harness the session runs now, as the desk's wrapper labels it, empty before it labels one.
	Launch string
	// Harness is the launcher the session's start labelled it with, empty for a session started before that label.
	Harness string
	State   string
	Code    int
	Turn    int64
	// Text is the last line the session printed, set by the runner when the harness exited with an error.
	Text string
	// Background says the agent's turn ended with background work still running, which the session counts no turn for:
	// Turn is the session's count before it. The runner numbers such ends itself.
	Background bool
}

// TranscriptTail reads a harness's log in the task's desk. Each call gives the rows that came since the last one, and
// reads nothing the desk has not gained.
type TranscriptTail interface {
	Next(ctx context.Context) ([]domain.TranscriptRow, error)
}

// Sessions starts and follows the harness session in a task's desk. Start of a session that is
// already live succeeds. Put writes a file in the desk. Watch calls on with the session's state now and on each change, until ctx
// ends or the session cannot be reached. Attach puts one more viewer on the session: closing its TTY
// ends that viewer and never the session. Screen reads the screen as text with lines of scrollback,
// and Type types text and presses enter, or wraps ErrBlocked and types nothing while the agent is blocked. ClearViewers ends every viewer on the task's session, which the
// runner that put them there can no longer end. A desk that cannot be reached has none, so that is
// not an error.
type Sessions interface {
	// Start runs the session of s labelled with HarnessLabel set to harness, so a later runner reads the right log.
	Start(ctx context.Context, s wire.TaskStart, harness string) error
	Put(ctx context.Context, task, path, text string) error
	Watch(ctx context.Context, task string, on func(SessionState)) error
	Attach(ctx context.Context, a wire.TermAttach) (TTY, error)
	Screen(ctx context.Context, task string, lines int) (string, error)
	Type(ctx context.Context, task, text string) error
	ClearViewers(ctx context.Context, task string) error
}

// TTY is one viewer's terminal on a session: its output, its keys and its size.
type TTY interface {
	io.ReadWriteCloser
	Resize(s wire.Size) error
}

// Link is one live link to the portal. Accept returns the portal's next op, and fails once the
// link is gone. Update is the build the portal's welcome named, nil for none.
type Link interface {
	Accept(ctx context.Context) (Stream, error)
	Update() *wire.Update
	Close() error
}

// Stream is one op the portal opened.
type Stream interface {
	Op() wire.Kind
	Decode(v any) error
	Reply(body any) error
	Fail(e *wire.Error) error
	Send(v any) error
	Recv(v any) error
	// Read and Write carry the raw bytes that follow the reply, such as term.attach frames.
	io.ReadWriter
	Close() error
}
