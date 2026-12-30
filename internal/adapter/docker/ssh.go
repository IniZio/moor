package docker

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"sync"

	"github.com/IniZio/moor/internal/domain"
)

// sshJoin adds the key in $1 to the Box user's authorised keys when absent, then joins the exec's pipes to the Box's
// own SSH server, which box-entry.sh starts on port 2222.
const sshJoin = `f=$HOME/.ssh/authorized_keys; grep -qxF "$1" "$f" || printf '%s\n' "$1" >>"$f" || exit 1
exec socat STDIO TCP:127.0.0.1:2222`

// SSH joins a stream to the SSH server of the task's running Box n through docker exec, so no port of the Box is
// published. Closing the stream, or ctx ending, ends the exec.
func (d *Docker) SSH(ctx context.Context, t domain.TaskID, n domain.BoxName, key string) (io.ReadWriteCloser, error) {
	if err := checkTask(t); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "docker", "exec", "-i", d.name(t, n.Part()), "sh", "-c", sshJoin, "sh", key)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("docker exec: %w", err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("docker exec: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("docker exec: %w", err)
	}
	return &sshExec{cmd: cmd, in: in, out: out}, nil
}

type sshExec struct {
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  io.Reader
	once sync.Once
}

func (s *sshExec) Read(p []byte) (int, error) {
	return s.out.Read(p) //nolint:wrapcheck // an io.Reader must return io.EOF itself
}

func (s *sshExec) Write(p []byte) (int, error) {
	return s.in.Write(p) //nolint:wrapcheck // an io.Writer's errors pass through as they are
}

// Close ends the input, which ends socat in the Box, then the exec.
func (s *sshExec) Close() error {
	s.once.Do(func() {
		_ = s.in.Close()
		_ = s.cmd.Process.Kill()
		_ = s.cmd.Wait()
	})
	return nil
}
