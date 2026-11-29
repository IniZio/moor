package domain

import "time"

// WarmState is a repository's warm state on one machine: the image committed from a clean Box after setup ran on the
// default branch at Commit, and the golden volume of that Box's inner Docker data. Key names the inputs it was built from.
type WarmState struct {
	Key     string
	Image   string
	Volume  string
	BuiltAt time.Time
	Commit  string
}
