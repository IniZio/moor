package docker

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// setupScript runs the repository's setup line in the work tree with bash, as the agent's own shell commands run,
// through the Box egress proxy, with the Box's own Docker. Its output goes to a file, so a line that works is kept to
// its last $2 lines and a line that fails shows them. The marker, written only after a run that worked, makes a repeat
// give those lines and run nothing, as the checkout's does. A failed run leaves no marker.
const setupScript = `set -u
line=$1
keep=$2
export http_proxy="$HTTP_PROXY" https_proxy="$HTTPS_PROXY" no_proxy="$NO_PROXY" GIT_SSL_CAINFO="$SSL_CERT_FILE" GIT_TERMINAL_PROMPT=0
export DOCKER_HOST=unix:///run/user/1000/docker.sock
cd /workspace
if [ -f .git/moor-setup ]; then cat .git/moor-setup; exit 0; fi
log=$(mktemp)
trap 'rm -f "$log"' EXIT
if bash -c "$line" >"$log" 2>&1; then
	tail -n "$keep" "$log" > .git/moor-setup
	cat .git/moor-setup
else
	tail -n "$keep" "$log" >&2
	exit 1
fi`

// OutputError is a failure that kept the tail of the output it came from. Error is the last lines on one line.
type OutputError struct{ Reason, Tail string }

func (e *OutputError) Error() string { return e.Reason }

const taskKeep = 20

// Setup runs the repository's setup line in the task's Box, in the work tree as the Box user, once: a line that worked
// is not run again, and Setup gives the tail of its output then and every time after. A failure gives the last lines
// of its output, which say why.
func (d *Docker) Setup(ctx context.Context, t domain.TaskID, line string) (string, error) {
	return d.setupKeeping(ctx, t, line, taskKeep)
}

func (d *Docker) setupKeeping(ctx context.Context, t domain.TaskID, line string, keep int) (string, error) {
	if err := checkTask(t); err != nil {
		return "", err
	}
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", "exec", "-u", "1000", d.name(t, string(Box)), "sh", "-c", setupScript, "sh", line, strconv.Itoa(keep))
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if msg := lastLines(errOut.String(), 10); msg != "" {
			return "", &OutputError{Reason: msg, Tail: domain.OutputTail(errOut.String())}
		}
		return "", fmt.Errorf("docker exec: %w", err)
	}
	return strings.TrimRight(out.String(), "\n"), nil
}
