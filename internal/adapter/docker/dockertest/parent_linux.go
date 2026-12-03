package dockertest

import (
	"os/exec"
	"syscall"
)

// DieWithParent has the kernel kill cmd when the test process ends, even by SIGKILL or a test timeout, which run no
// cleanup. A runner left running would keep its Boxes up long after the test.
func DieWithParent(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL
}
