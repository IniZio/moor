package domain

// RunOn is what a person may pick for one Run: the harness, empty for the spec's own, and a branch of the home to
// read the spec, skills and setup lines at, empty for the newest copy.
type RunOn struct {
	Harness, HomeRef string
	// Inputs are the saved task's inputs the person gave by name.
	Inputs map[string]string
}
