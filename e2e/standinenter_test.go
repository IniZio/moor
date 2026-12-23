package e2e

import (
	"strings"
	"testing"
)

// lateEnter runs the stand-in under herdr-core and has it hear "ready". It then types "late", stops the stand-in,
// presses Enter, waits past the half-second deadline of the stand-in's read, lets it go on and prints its screen.
// When the stand-in is not stopped or let go, it prints a line that starts "stall failed:".
const lateEnter = `hc server start >/dev/null 2>&1
hc run --bg --no-parent --name agent bash.real /usr/local/lib/harness/standin >/dev/null
hc keys agent r e a d y enter >/dev/null
for i in $(seq 40); do hc read agent | grep -qF 'standin heard: ready' && break; sleep 0.25; done
hc keys agent l a t e >/dev/null
sleep 0.3
pids=$(pgrep -fx 'bash.real /usr/local/lib/harness/standin')
pid=
if [[ $pids =~ ^[1-9][0-9]*$ ]]; then
  pid=$pids
  kill -STOP "$pid" || { echo "stall failed: kill -STOP $pid failed"; pid=; }
else
  echo "stall failed: pgrep found not exactly one stand-in process id: [${pids//$'\n'/ }]"
fi
hc keys agent enter >/dev/null
sleep 1.2
if [ -n "$pid" ]; then kill -CONT "$pid" || echo "stall failed: kill -CONT $pid failed"; fi
for i in $(seq 12); do hc read agent | grep -qF 'standin heard: late' && break; sleep 0.25; done
hc read agent
`

// An Enter the stand-in reads only once its read's deadline has passed still ends the line it typed.
func TestTheStandInHearsALineWhoseEnterIsReadAtTheReadDeadline(t *testing.T) {
	dockerTest(t)
	out, err := runCmd("docker", "run", "--rm", "--entrypoint", "/usr/bin/bash.real", "-e", "MOOR_INSTRUCTIONS=/dev/null",
		image("desk"), "-c", lateEnter)
	if err != nil || !strings.Contains(out, "standin heard: ready") {
		t.Fatalf("the stand-in never heard its first line (%v), so the run proves nothing: %q", err, out)
	}
	if strings.Contains(out, "stall failed:") {
		t.Fatalf("the stand-in was not stalled, so the run proves nothing: %q", out)
	}
	if !strings.Contains(out, "standin heard: late") {
		t.Errorf("the stand-in lost the line whose Enter it read at its read deadline: %q", out)
	}
}
