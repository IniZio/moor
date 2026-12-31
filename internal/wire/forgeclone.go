package wire

// ForgeClone asks the runner to bring Repo's work tree in beside the running session at /workspace/<name>, as a
// prefetch start does, on the task's pinned images. A runner before ProtoForgeClone is never asked.
type ForgeClone struct {
	Fence
	Repo   RepoStart    `json:"repo"`
	Images *Images      `json:"images,omitempty"`
	Git    *GitIdentity `json:"git,omitempty"`
}

// ForgeCloneReply is the work tree's directory below /workspace and the commit it holds.
type ForgeCloneReply struct {
	Dir    string `json:"dir"`
	Commit string `json:"commit"`
}
