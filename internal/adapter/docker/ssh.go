package docker

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"sync"

	"github.com/IniZio/moor/internal/domain"
)

// sshKeyAdd adds the key in $1 to the Box user's authorised keys when absent.
const sshKeyAdd = `f=$HOME/.ssh/authorized_keys; grep -qxF "$1" "$f" || printf '%s\n' "$1" >>"$f" || exit 1
`

// sshJoin joins the exec's pipes to the Box's own SSH server, which box-entry.sh starts on port 2222.
const sshJoin = sshKeyAdd + `exec socat STDIO TCP:127.0.0.1:2222`

// SSH joins a stream to the SSH server of the task's running Box n through docker exec, so no port of the Box is
// published. Closing the stream, or ctx ending, ends the exec. With resume it joins the Box's ssh relay, and the SSH
// server as without it when no relay speaks there.
func (d *Docker) SSH(ctx context.Context, t domain.TaskID, n domain.BoxName, key string, resume bool) (io.ReadWriteCloser, error) {
	if err := checkTask(t); err != nil {
		return nil, err
	}
	box := d.name(t, n.Part())
	if resume {
		s, err := d.sshRelay(ctx, box, key)
		if err == nil {
			return s, nil
		}
		slog.Warn("this ssh will not resume after a cut: the Box's ssh relay did not start", "box", box, "err", err)
	}
	return startSSH(d.command(ctx, "exec", "-i", box, "sh", "-c", sshJoin, "sh", key))
}

func startSSH(cmd *exec.Cmd) (*sshExec, error) {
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

// Close ends the input, which ends socat or the relay's attach in the Box, then the exec.
func (s *sshExec) Close() error {
	s.once.Do(func() {
		_ = s.in.Close()
		_ = s.cmd.Process.Kill()
		_ = s.cmd.Wait()
	})
	return nil
}
