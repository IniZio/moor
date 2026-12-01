package domain

import (
	"crypto/sha256"
	"encoding/hex"
)

// Lock is what a task started from, written at its first start and read by every later start of it, so a new runner,
// a newer home or new images change nothing a kept task runs with. Unknown names each field not filled yet, with why;
// the runner fills the commit, Box image id and harness once the start is up.
type Lock struct {
	Repo     string            `json:"repo"`
	Commit   Commit            `json:"commit,omitempty"`
	Home     Commit            `json:"home,omitempty"`
	Skills   []string          `json:"skills,omitempty"`
	Contract string            `json:"contract,omitempty"`
	Images   LockImages        `json:"images"`
	BoxImage string            `json:"box_image,omitempty"`
	Runner   string            `json:"runner,omitempty"`
	Harness  string            `json:"harness,omitempty"`
	Model    string            `json:"model,omitempty"`
	Settings string            `json:"settings,omitempty"`
	Unknown  map[string]string `json:"unknown,omitempty"`
}

// LockImages are the task images by name.
type LockImages struct {
	Box   string `json:"box,omitempty"`
	Desk  string `json:"desk,omitempty"`
	Relay string `json:"relay,omitempty"`
	Proxy string `json:"proxy,omitempty"`
}

// Started is what the runner says a start of the task ran on: the commit checked out, the Box image's id and the
// harness with its version.
type Started struct {
	Commit   Commit
	BoxImage string
	Harness  string
}

// Fill sets each field the lock does not have yet from what the start ran on, and says whether it set any.
func (l *Lock) Fill(s Started) bool {
	changed := false
	set := func(field *string, key, value string) {
		if *field == "" && value != "" {
			*field, changed = value, true
			delete(l.Unknown, key)
		}
	}
	commit := string(l.Commit)
	set(&commit, "commit", string(s.Commit))
	l.Commit = Commit(commit)
	set(&l.BoxImage, "box_image", s.BoxImage)
	set(&l.Harness, "harness", s.Harness)
	return changed
}

// TextSum is the short sha256 of a text, which tells two texts apart in a lock.
func TextSum(text string) string {
	sum := sha256.Sum256([]byte(text))
	return "sha256:" + hex.EncodeToString(sum[:6])
}
