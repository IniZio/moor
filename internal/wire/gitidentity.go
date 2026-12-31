package wire

// GitIdentity is the name and email a task's commits carry, written into each work tree's own git config at a start.
// Empty is nothing known, and writes nothing.
type GitIdentity struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email,omitempty"`
}
