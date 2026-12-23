package domain

import (
	"errors"
	"fmt"
)

// ErrCopyMoved is what a save of a stored copy gives when the stored version is not the one the caller read. A
// *CopyMovedError wraps it, with the stored version.
var ErrCopyMoved = errors.New("the stored copy moved past the version read")

// CopyMovedError says which version the stored copy has now, so the caller loads again from there.
type CopyMovedError struct{ Stored int64 }

func (e *CopyMovedError) Error() string {
	return fmt.Sprintf("%v: the stored version is %d", ErrCopyMoved, e.Stored)
}

func (e *CopyMovedError) Unwrap() error { return ErrCopyMoved }

// CopySaved is the stored copy of one repository of an arm run, which every proxy of the arm loads and saves to. A
// copy nobody saved has version 0.
type CopySaved struct {
	// Version is 1 at the first save, and each accepted save adds 1.
	Version int64
	// Seeded is the arm's one picture of the repository, nil until a proxy sends it. The first save that sends one
	// sets it, and no later save changes it.
	Seeded *CopySeed
	// Made is what the arm wrote there, and Bundle is a git bundle of the commits it pushed.
	Made   ShadowMade
	Bundle []byte
}

// CopySeed is the repository as the arm first saw it: every ref with its commit, covering branches, tags and pull
// request refs, and the number of GitHub's newest issue or pull request, from which the arm's pull requests count on.
type CopySeed struct {
	Refs   map[string]Commit
	Newest int
}
