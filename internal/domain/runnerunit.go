package domain

// RunnerUnit is the name of the systemd user service that runs the moor runner of the host id. Join installs it, and the
// Hosts page names it in the commands that read its log and restart it.
func RunnerUnit(id string) string { return "moor-runner-" + id + ".service" }

// RunnerUnitPrefix starts the name of every runner service, whichever host it is for.
const RunnerUnitPrefix = "moor-runner-"

// RunnerNoService is why a runner refuses an update when no service manager would start the new build. The Hosts page
// reads it to tell a person what to do by hand.
const RunnerNoService = "this runner runs outside a service manager, so nothing would start a new build: update it by hand"
