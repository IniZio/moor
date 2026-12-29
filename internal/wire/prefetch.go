package wire

// TaskStartReply is the commit checked out, the Box image's id and the harness a start ran on; older runners send none.
type TaskStartReply struct {
	Commit string `json:"commit,omitempty"`
	// Prefetched answers a prefetch start, nil for any other.
	Prefetched *Prefetched `json:"prefetched,omitempty"`
	BoxImage   string      `json:"box_image,omitempty"`
	Harness    string      `json:"harness,omitempty"`
	// Summary, on a revive's reply, says the agent was started on the written summary, as its harness keeps no session
	// of its own. Every runner that revives sets it, so a revive's reply without it resumed the agent's session.
	Summary bool `json:"summary,omitempty"`
	// Joined, on a revive's reply, says the desk ran on and its session was joined, so nothing is noted or told.
	Joined bool `json:"joined,omitempty"`
}

// RepoStart is one repository of a prefetch start: the ref and commit to check out, none for the default branch's tip.
type RepoStart struct {
	Repo   Repo   `json:"repo"`
	Ref    string `json:"ref,omitempty"`
	Commit string `json:"commit,omitempty"`
}

// Prefetched holds, per repository in the start's order, the commit its files were placed from, empty where none were.
type Prefetched struct {
	Commits []RepoCommit `json:"commits"`
}

type RepoCommit struct {
	Repo   Repo   `json:"repo"`
	Commit string `json:"commit,omitempty"`
}
