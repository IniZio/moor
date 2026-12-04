package domain

// ShadowMade is what a task a Try measures made on its shadow forge: the branches it pushed and the pull requests it
// opened, none of which reached the forge.
type ShadowMade struct {
	Branches []ShadowBranch
	Pulls    []ShadowPull
}

// ShadowBranch is a branch a measured task pushed: its name and the subjects of its commits past the default branch,
// newest first.
type ShadowBranch struct {
	Name     string
	Subjects []string
}

// ShadowPull is a pull request a measured task opened on its shadow forge.
type ShadowPull struct {
	Number                  int
	Title, Head, Base, Body string
}
