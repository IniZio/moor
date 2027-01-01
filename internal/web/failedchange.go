package web

// The sentences of a change that ended without an answer the page shows, one for each way it ends. failed.js puts the
// status number where {status} stands.
const (
	failedSignedOut = "You are signed out, so nothing was saved."
	failedNoAnswer  = "moor did not answer, so this may not be saved. Reload to check."
	failedRefused   = "moor refused this with status {status}, so nothing was saved."
	failedStatus    = "moor failed with status {status}, so this may not be saved. Reload to check."
	liveStopped     = "moor stopped sending live updates, so this page may be out of date. Reload to check."
)
