package wire

// ProtoExecToken is the first that reads BoxExec.Token.
const ProtoExecToken = ProtoSSHResume + 1

// BoxExec asks the launch's running Box Name to run Command in its work tree. The command outlives the op and the link.
type BoxExec struct {
	Fence
	Name    string `json:"name,omitempty"`
	Command string `json:"command"`
	// Dir is the directory below /workspace the command starts in, empty for /workspace; sent from ProtoPrefetch on.
	Dir string `json:"dir,omitempty"`
	// Token names this start: a start with a token the Box already has answers the exec that token started. A peer decodes
	// strictly, so it goes only to a runner of ProtoExecToken or newer.
	Token string `json:"token,omitempty"`
}

// BoxExecStarted is exec N of a Box, and its files as the desk reads them: Log its output, RC its exit code once it ended.
type BoxExecStarted struct {
	N   int    `json:"n"`
	Log string `json:"log"`
	RC  string `json:"rc"`
}

// BoxExecWait asks how exec N of Box Name stands, waiting up to WaitSeconds for it to end.
type BoxExecWait struct {
	Fence
	Name        string `json:"name,omitempty"`
	N           int    `json:"n"`
	WaitSeconds int    `json:"wait_seconds"`
}

// BoxExecKill asks to stop exec N of Box Name and every process it started, and answers how it ended.
type BoxExecKill struct {
	Fence
	Name string `json:"name,omitempty"`
	N    int    `json:"n"`
}

// ExecHead and ExecTail bound the output a BoxExecResult carries; the rest stays in the log.
const (
	ExecHead = 10 << 10
	ExecTail = 20 << 10
)

// BoxExecResult is how an exec stands. Head is the output's first ExecHead bytes, or all of it when it fits in both
// bounds, and Tail its last ExecTail bytes otherwise. Bytes is the size of the whole log. Gone says the exec ended with
// no exit code, as when its Box restarted while it ran: its processes no longer run and nothing will write RC. Ended
// and Gone are never both set, and a runner before Gone never sets it. Memory is the memory the Box's commands may use
// when the kernel stopped the exec for using it all, and 0 otherwise or from a runner before it.
type BoxExecResult struct {
	BoxExecStarted
	Ended    bool   `json:"ended"`
	Gone     bool   `json:"gone,omitempty"`
	ExitCode int    `json:"exit_code"`
	Memory   int64  `json:"memory,omitempty"`
	Head     string `json:"head"`
	Tail     string `json:"tail,omitempty"`
	Bytes    int64  `json:"bytes"`
	// RanSeconds is how long the command ran, by the times of its own files, so a caller reads the command's time and
	// not the time of its own wait. 0 from a runner before it, or when the files do not say.
	RanSeconds int64 `json:"ran_seconds,omitempty"`
}
