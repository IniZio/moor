package domain

import "strconv"

// Exec is one command a task's Box runs apart from the op that asked for it. Its record is files in ExecDir on the
// task's share, which every Box of the task and its desk mount at /share: Cmd holds the command, and making it picks
// N, so two execs at once in one Box never take one number; its time is when the exec started. Group holds the id of
// the process group the command leads and that leader's start time, so a kill finds every process the command
// started and never signals a group whose id a Box restart gave to another command. Log is the output, and RC the exit
// code, written once the command ended.
type Exec struct {
	Box BoxName
	N   int
}

// ExecDir is where a Box's execs keep their files.
func ExecDir(b BoxName) string { return "/share/box/" + string(b) }

func (e Exec) file(ext string) string { return ExecDir(e.Box) + "/" + strconv.Itoa(e.N) + ext }

func (e Exec) Cmd() string   { return e.file(".cmd") }
func (e Exec) Group() string { return e.file(".group") }
func (e Exec) Log() string   { return e.file(".log") }
func (e Exec) RC() string    { return e.file(".rc") }
