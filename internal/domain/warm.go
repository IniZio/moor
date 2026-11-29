package domain

import "time"

// WarmState is a repository's warm state on one machine: the image committed from a clean Box after the repository's
// setup command ran on its default branch, and the golden volume that holds that Box's inner Docker data. Both are
// Docker objects of that machine. Key names the inputs it was built from, and Commit the default branch commit.
type WarmState struct {
	Key     string
	Image   string
	Volume  string
	BuiltAt time.Time
	Commit  string
}
