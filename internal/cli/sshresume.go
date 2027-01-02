package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/IniZio/moor/internal/resume"
)

// The carrier pings every 15 s, redials after 45 s without a word, waits 1 s doubling to 30 s between redials, and
// gives up once a cut has lasted 12 h, as long as the relay keeps a detached session. A redial has 2 min to reach the
// far side's first bytes, which leaves a sleeping Box time to wake.
const (
	sshPing     = 15 * time.Second
	sshSilence  = 45 * time.Second
	sshBackoff  = time.Second
	sshMaxWait  = 30 * time.Second
	sshGiveUpIn = 12 * time.Hour
	sshAnswerIn = 2 * time.Minute
)

// sshBanner is how a bare SSH server opens, as long as resume.Banner.
const sshBanner = "SSH-2.0-"

// sshBye is how long a hang-up waits for the relay to take the session's close, so it keeps no dead session; tests
// shorten it.
var sshBye = time.Second

// sshWait is the pause between redials; tests replace it.
var sshWait = func(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// carrier carries ssh's bytes between env's input and output and the Box. The far side speaks first: sshBanner is the
// Box's SSH server itself, carried as is, and resume.Banner is the Box's relay, carried in a resume.Session that redials
// on a cut, signing each attach with the person's ssh key. Dial's limit bounds the handshake alone, and 0 is none.
type carrier struct {
	env    Env
	box    string
	dial   func(ctx context.Context, limit time.Duration) (wsConn, *http.Response, error)
	signer ssh.Signer
	wait   func(context.Context, time.Duration) error
	now    func() time.Time
	bye    time.Duration
}

func (c carrier) run(ctx context.Context) error {
	t, resp, err := c.dial(ctx, 0)
	if err != nil {
		return sshRefusal(resp, err)
	}
	hangup := context.AfterFunc(ctx, func() { _ = t.Close() })
	defer hangup()
	head, err := firstBytes(t)
	switch {
	case err != nil:
		_ = t.Close()
		return err
	case head == sshBanner:
		return c.plain(t, head)
	case head == resume.Banner:
		hangup()
		if err := c.framed(ctx, &watched{ReadWriteCloser: t}); ctx.Err() == nil {
			return err
		}
		return nil
	}
	_ = t.Close()
	return c.strange(head)
}

// firstBytes is the far side's banner, read before this side sends a byte.
func firstBytes(t io.Reader) (string, error) {
	head := make([]byte, len(resume.Banner))
	if _, err := io.ReadFull(t, head); err != nil {
		return "", fmt.Errorf("ssh: read the Box's first bytes: %w", err)
	}
	return string(head), nil
}

func (c carrier) strange(head string) error {
	return fmt.Errorf("ssh: %s opened with %q, which is neither ssh nor moor's relay", c.box, head)
}

func (c carrier) plain(t wsConn, head string) error {
	defer func() { _ = t.Close() }()
	go func() {
		_, _ = io.Copy(t, c.env.In)
		_ = t.Conn.Close()
	}()
	if _, err := io.WriteString(c.env.Out, head); err != nil {
		return nil
	}
	_, _ = io.Copy(c.env.Out, t)
	return nil
}

func (c carrier) framed(ctx context.Context, t *watched) error {
	attach := uint64(1)
	s := resume.NewSession(resume.NewID(), resume.Config{Ping: sshPing, Silence: sshSilence, Proof: func(id resume.ID) []byte {
		p, _ := resume.Prove(c.signer, id, attach, c.box)
		return p
	}})
	out := c.pipe(s)
	var cutAt time.Time
	var wait time.Duration
	for {
		err := c.attachUntil(ctx, s, t)
		if over, why := c.over(ctx, err, out); over {
			return why
		}
		if t.opened || cutAt.IsZero() {
			cutAt, wait = c.now(), 0
			_, _ = fmt.Fprintf(c.env.Err, "moor: reconnecting to %s…\n", c.box)
		}
		if t, err = c.redial(ctx, cutAt, &wait, &attach); err != nil {
			return err
		}
	}
}

// attachUntil is s.Attach(t), which ctx's end cuts short: it closes the session and gives the relay c.bye to take that.
func (c carrier) attachUntil(ctx context.Context, s *resume.Session, t io.ReadWriteCloser) error {
	stop := context.AfterFunc(ctx, func() {
		_ = s.Close()
		time.AfterFunc(c.bye, func() { _ = t.Close() })
	})
	defer stop()
	return s.Attach(t) //nolint:wrapcheck // final reads which error it is
}

// pipe carries ssh's input into s and s to ssh's output. The channel it gives closes once ssh has the Box's last byte or
// reads no more. The session then ends from this side too, whether or not ssh has closed its input, and a cut after
// that needs no redial.
func (c carrier) pipe(s *resume.Session) <-chan struct{} {
	go func() {
		_, _ = io.Copy(s, c.env.In)
		_ = s.Close()
	}()
	out := make(chan struct{})
	go func() {
		_, _ = io.Copy(c.env.Out, s)
		close(out)
		_ = s.Close()
		_, _ = io.Copy(io.Discard, s)
	}()
	return out
}

// over is whether an attach that gave err was the last, and then why, nil when the connection ended as it should: a
// hang-up, or every byte for ssh written.
func (c carrier) over(ctx context.Context, err error, out <-chan struct{}) (bool, error) {
	if ctx.Err() != nil {
		return true, nil
	}
	if err == nil {
		<-out
		return true, nil
	}
	select {
	case <-out:
		return true, nil
	default:
	}
	why := c.final(err)
	return why != nil, why
}

// final is why a cut that err ended cannot be resumed, or nil when a redial may resume it.
func (c carrier) final(err error) error {
	if errors.Is(err, resume.ErrRefused) {
		return fmt.Errorf("ssh: %s refused this connection: %s", c.box, strings.TrimPrefix(err.Error(), resume.ErrRefused.Error()+": "))
	}
	if errors.Is(err, resume.ErrTooOld) || errors.Is(err, resume.ErrProtocol) || errors.Is(err, resume.ErrFrame) {
		return fmt.Errorf("ssh: %w", err)
	}
	return nil
}

// redial tries until the relay answers, raising the attach number and the wait each try, and gives up once the cut
// that began at cutAt has lasted sshGiveUpIn or an answer says that waiting will not help.
func (c carrier) redial(ctx context.Context, cutAt time.Time, wait *time.Duration, attach *uint64) (*watched, error) {
	for {
		if c.now().Sub(cutAt) >= sshGiveUpIn {
			return nil, fmt.Errorf("ssh: gave up on %s after %s cut off", c.box, sshGiveUpIn)
		}
		*wait = min(max(2**wait, sshBackoff), sshMaxWait)
		if err := c.wait(ctx, *wait); err != nil {
			return nil, err
		}
		*attach++
		if t, err := c.try(ctx); t != nil || err != nil {
			return t, err
		}
	}
}

// try is one redial: the transport once the relay's banner is in, an error that ends the connection, or neither when a
// later try may get through.
func (c carrier) try(ctx context.Context) (*watched, error) {
	t, resp, err := c.dial(ctx, sshAnswerIn)
	if err != nil {
		if resp != nil && resp.StatusCode < http.StatusInternalServerError {
			return nil, sshRefusal(resp, err)
		}
		return nil, nil //nolint:nilnil // neither: try again
	}
	late := time.AfterFunc(sshAnswerIn, func() { _ = t.Close() })
	hangup := context.AfterFunc(ctx, func() { _ = t.Close() })
	head, err := firstBytes(t)
	late.Stop()
	hangup()
	if err == nil && head == resume.Banner {
		return &watched{ReadWriteCloser: t, back: func() { _, _ = fmt.Fprintln(c.env.Err, "moor: reconnected") }}, nil
	}
	_ = t.Close()
	switch {
	case err != nil:
		return nil, nil //nolint:nilnil // neither: try again
	case head == sshBanner:
		return nil, fmt.Errorf("ssh: %s no longer keeps this connection, so run ssh again", c.box)
	}
	return nil, c.strange(head)
}

// watched is one transport to the relay past its banner. It notes the relay's opening, which comes only once the relay
// has accepted this side's, and runs back then. A refusal is a close frame and no opening.
type watched struct {
	io.ReadWriteCloser
	read   bool
	opened bool
	back   func()
}

func (w *watched) Read(p []byte) (int, error) {
	n, err := w.ReadWriteCloser.Read(p)
	if n > 0 && !w.read {
		w.read = true
		w.opened = p[0] == byte(resume.TypeHello) || p[0] == byte(resume.TypeResume)
		if w.opened && w.back != nil {
			w.back()
		}
	}
	return n, err //nolint:wrapcheck // io.EOF must reach the reader as itself
}
