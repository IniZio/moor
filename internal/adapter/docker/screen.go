package docker

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// ErrNoScreen is a Box whose display x11vnc could not open. Its error says x11vnc's first line.
var ErrNoScreen = errors.New("the Box has no screen")

// socatLine is how socat starts each line it logs itself, such as the warning that its child exited, and vncStamp the
// time and stars x11vnc starts its own lines with.
var (
	socatLine = regexp.MustCompile(`^\d{4}/\d\d/\d\d \d\d:\d\d:\d\d socat\[\d+\] `)
	vncStamp  = regexp.MustCompile(`^(\d\d/\d\d/\d{4} \d\d:\d\d:\d\d )?[*\s]*`)
)

const stderrCap = 8 << 10

const rfbHello = "RFB "

// helloWait bounds x11vnc's first bytes: a healthy one sends them in about 0.2 s, an agent's stand-in or a hung display
// never does.
const helloWait = 10 * time.Second

// Screen opens a viewer on the display of the task's running Box n: one x11vnc -inetd, given a socket by socat since a
// docker exec pipe is none, ignoring input unless steer. It fails with ErrNoScreen and x11vnc's first line. Closing the
// stream, or ctx ending, ends this viewer's x11vnc and socat in the Box and leaves other viewers'. An x11vnc silent for
// helloWait ends the same way, with ErrNoScreen.
func (d *Docker) Screen(ctx context.Context, t domain.TaskID, n domain.BoxName, steer bool) (io.ReadWriteCloser, error) {
	if err := checkTask(t); err != nil {
		return nil, err
	}
	mark := make([]byte, 8)
	if _, err := rand.Read(mark); err != nil {
		return nil, fmt.Errorf("screen: %w", err)
	}
	s := &screenExec{container: d.name(t, n.Part()), mark: "MOOR_SCREEN=" + hex.EncodeToString(mark)}
	// Under -inetd and -q x11vnc sends its error output to /dev/null unless -o names a log.
	vnc := "x11vnc -inetd -display \\:0 -nopw -q -o /dev/stderr -env " + s.mark
	if !steer {
		vnc += " -viewonly"
	}
	s.cmd = exec.Command("docker", "exec", "-i", s.container, "socat", "STDIO", "EXEC:"+vnc)
	s.cmd.Stderr = &s.stderr
	var err error
	if s.in, err = s.cmd.StdinPipe(); err != nil {
		return nil, fmt.Errorf("docker exec: %w", err)
	}
	out, err := s.cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("docker exec: %w", err)
	}
	if err := s.cmd.Start(); err != nil {
		return nil, fmt.Errorf("docker exec: %w", err)
	}
	s.out = bufio.NewReader(out)
	if err := s.hello(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// hello waits for x11vnc's first bytes, at most helloWait and while ctx lasts, and ends the viewer when they are not RFB.
func (s *screenExec) hello(ctx context.Context) error {
	stop := context.AfterFunc(ctx, func() { _ = s.Close() })
	silent := time.AfterFunc(helloWait, func() { _ = s.Close() })
	hello, err := s.out.Peek(len(rfbHello))
	spoke := silent.Stop()
	if err == nil && string(hello) == rfbHello && spoke {
		return nil
	}
	if !stop() || !spoke {
		_ = s.Close()
		if !spoke {
			return fmt.Errorf("%w: x11vnc sent nothing in %d seconds", ErrNoScreen, helloWait/time.Second)
		}
		return fmt.Errorf("screen: %w", context.Cause(ctx))
	}
	_ = s.in.Close()
	_ = s.cmd.Wait()
	_ = s.Close()
	return fmt.Errorf("%w: %s", ErrNoScreen, firstOf(s.stderr.String(), string(hello)))
}

// firstOf is x11vnc's first line with words, past socat's own, or what the viewer read instead of RFB.
func firstOf(stderr, read string) string {
	for l := range strings.Lines(stderr) {
		if l = strings.TrimSpace(vncStamp.ReplaceAllString(l, "")); l != "" && !socatLine.MatchString(l) {
			return l
		}
	}
	return fmt.Sprintf("x11vnc said nothing and sent %q", read)
}

type screenExec struct {
	container string
	// mark is in the command line of this viewer's socat and x11vnc only, so a kill by it ends them and no other.
	mark   string
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    *bufio.Reader
	stderr capped
	once   sync.Once
	err    error
}

func (s *screenExec) Read(p []byte) (int, error) {
	return s.out.Read(p) //nolint:wrapcheck // an io.Reader must return io.EOF itself
}

func (s *screenExec) Write(p []byte) (int, error) {
	return s.in.Write(p) //nolint:wrapcheck // an io.Writer's errors pass through as they are
}

// Close kills the viewer's processes in the Box, since x11vnc outlives its exec and ignores SIGTERM, then the exec.
// pkill finding none, or the Box gone with them, exits 1, which is the end this wants.
func (s *screenExec) Close() error {
	s.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), killWait)
		defer cancel()
		out, err := exec.CommandContext(ctx, "docker", "exec", s.container, "pkill", "-KILL", "-f", s.mark).CombinedOutput()
		var exit *exec.ExitError
		if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
			s.err = fmt.Errorf("end the screen's x11vnc: %w: %s", err, bytes.TrimSpace(out))
		}
		_ = s.in.Close()
		_ = s.cmd.Process.Kill()
		_ = s.cmd.Wait()
	})
	return s.err
}

type capped struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (c *capped) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.buf.Write(p[:min(len(p), max(0, stderrCap-c.buf.Len()))])
	return len(p), nil
}

func (c *capped) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}
