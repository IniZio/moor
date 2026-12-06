package e2e

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fedExec is docker exec of script under sh in container, with input on its stdin. Docker now and then loses the end
// of an exec's input, and a command that reads to that end then waits for good. So script reads exactly the bytes of
// input, through head, and never waits on the end Docker sends.
func fedExec(ctx context.Context, container, input, script string, opts ...string) *exec.Cmd {
	args := append(append([]string{"exec", "-i"}, opts...), container, "sh", "-c", `head -c "$0" | { `+script+"\n}", strconv.Itoa(len(input)))
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdin = strings.NewReader(input)
	return cmd
}

func TestFedExecEndsWhenDockerLosesTheEndOfItsInput(t *testing.T) {
	dockerTest(t)
	c := "moor-test-fed-" + randHex(t, 3)
	mustRun(t, "docker", "run", "-d", "--name", c, "--entrypoint", "sleep", image("desk"), "infinity")
	t.Cleanup(func() { _, _ = runCmd("docker", "rm", "-f", c) })
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := fedExec(ctx, c, "the whole script\n", "cat > /tmp/fed")
	never, open, err := os.Pipe()
	must(t, err)
	t.Cleanup(func() { _ = open.Close(); _ = never.Close() })
	_, err = open.WriteString("the whole script\n")
	must(t, err)
	cmd.Stdin = never
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("docker exec still waited for the end of its input: %v: %s", err, out)
	}
	if got := mustRun(t, "docker", "exec", c, "cat", "/tmp/fed"); got != "the whole script\n" {
		t.Errorf("the command read %q", got)
	}
}
