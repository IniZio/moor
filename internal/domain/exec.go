package domain

import (
	"errors"
	"regexp"
	"strconv"
)

// Exec is one command a task's Box runs apart from the op that asked for it. Its record is files in ExecDir on the
// task's share, which every Box of the task and its desk mount at /share: Cmd holds the command, and making it picks
// N, so two execs at once in one Box never take one number; its time is when the exec started. Group holds the id of
// the process group the command leads and that leader's start time, so a kill finds every process the command
// started and never signals a group whose id a Box restart gave to another command. Log is the output, and RC the exit
// code, written once the command ended. Group also holds the wrapper that waits for the leader and writes RC.
type Exec struct {
	Box BoxName
	N   int
}

// ExecStart is a command to start in a Box. Token names the start, so asking again with it finds the exec it started, or
// starts it when it never did. Repeat says the start may have been asked already, so it goes to no runner that would not
// know the token and run the command again.
type ExecStart struct {
	Command string
	Token   string
	Repeat  bool
}

// ErrNoExecToken is a start that may have run on a runner that keeps no token of it, so asking again could run it twice.
var ErrNoExecToken = errors.New("the runner keeps no token of a start")

var execToken = regexp.MustCompile(`^[0-9a-f]{32}$`)

// IsExecToken is true for a token a start may carry, which is safe as a file name.
func IsExecToken(s string) bool { return execToken.MatchString(s) }

// ExecState is how an exec stands as its files and processes show it.
type ExecState int

const (
	// ExecUnknown is an exec whose command file does not exist: it never started.
	ExecUnknown ExecState = iota
	// ExecRunning is an exec with no RC whose leader or wrapper still runs, or that has not recorded its group yet.
	ExecRunning
	// ExecEnded is an exec whose RC holds its exit code.
	ExecEnded
	// ExecGone is an exec with no RC whose leader and wrapper both no longer run, as after its Box restarted: nothing
	// will ever write its RC.
	ExecGone
)

// ExecCodeUnknown is the exit code of an exec whose RC holds no code: a command's own code is 0 to 255. Its wrapper
// writes the RC whole, so one that holds no code never will.
const ExecCodeUnknown = -1

// ExecDir is where a Box's execs keep their files.
func ExecDir(b BoxName) string { return "/share/box/" + string(b) }

func (e Exec) file(ext string) string { return ExecDir(e.Box) + "/" + strconv.Itoa(e.N) + ext }

func (e Exec) Cmd() string   { return e.file(".cmd") }
func (e Exec) Group() string { return e.file(".group") }
func (e Exec) Log() string   { return e.file(".log") }
func (e Exec) RC() string    { return e.file(".rc") }
