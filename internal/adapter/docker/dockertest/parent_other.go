//go:build !linux

package dockertest

import "os/exec"

// DieWithParent does nothing off Linux, which has no parent-death signal.
func DieWithParent(*exec.Cmd) {}
