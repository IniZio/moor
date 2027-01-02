package cli

import (
	"bytes"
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
// gives up once a cut has lasted 12 h, as long as the relay keeps a detached session.
const (
	sshPing     = 15 * time.Second
	sshSilence  = 45 * time.Second
	sshBackoff  = time.Second
	sshMaxWait  = 30 * time.Second
	sshGiveUpIn = 12 * time.Hour
)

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

// carrier carries ssh's bytes between env's input and output and the Box. A far side that opens with "SSH-2.0-" is
// the Box's SSH server itself, carried as is. Any other is the Box's relay, carried in a resume.Session that redials
// on a cut, signing each attach with the person's ssh key.
type carrier struct {
	env    Env
	box    string
	dial   func(context.Context) (wsConn, *http.Response, error)
	signer ssh.Signer
	wait   func(context.Context, time.Duration) error
	now    func() time.Time
}

func (c carrier) run(ctx context.Context) error {
	t, resp, err := c.dial(ctx)
	if err != nil {
		return sshRefusal(resp, err)
	}
	var head [8]byte
	if _, err := io.ReadFull(t, head[:]); err != nil {
		_ = t.Close()
		return fmt.Errorf("ssh: read the Box's first bytes: %w", err)
	}
	if string(head[:]) == "SSH-2.0-" {
		return c.plain(t, head[:])
	}
	peeked := io.MultiReader(bytes.NewReader(head[:]), t)
	open, err := resume.ReadFrame(peeked)
	if err == nil && open.Type != resume.TypeHello {
		err = fmt.Errorf("%w: opened with type %d", resume.ErrProtocol, open.Type)
	}
	var id resume.ID
	if err == nil {
		id, err = resume.OpeningID(open)
	}
	if err != nil {
		_ = t.Close()
		return fmt.Errorf("ssh: the Box opened with neither ssh nor a session: %w", err)
	}
	var again bytes.Buffer
	_ = resume.WriteFrame(&again, open)
	return c.framed(ctx, id, &watched{ReadWriteCloser: t, r: io.MultiReader(&again, t)})
}

func (c carrier) plain(t wsConn, head []byte) error {
	defer func() { _ = t.Close() }()
	go func() {
		_, _ = io.Copy(t, c.env.In)
		_ = t.Conn.Close()
	}()
	if _, err := c.env.Out.Write(head); err != nil {
		return nil
	}
	_, _ = io.Copy(c.env.Out, t)
	return nil
}

func (c carrier) framed(ctx context.Context, id resume.ID, t *watched) error {
	attach := uint64(1)
	s := resume.NewSession(id, resume.Config{Ping: sshPing, Silence: sshSilence, Proof: func(id resume.ID) []byte {
		p, _ := resume.Prove(c.signer, id, attach, c.box)
		return p
	}})
	go func() {
		_, _ = io.Copy(s, c.env.In)
		_ = s.Close()
	}()
	out := make(chan struct{})
	go func() {
		_, _ = io.Copy(c.env.Out, s)
		close(out)
	}()
	var cutAt time.Time
	var wait time.Duration
	for {
		err := s.Attach(t)
		if err == nil {
			<-out
			return nil
		}
		if err := c.final(t, err); err != nil {
			return err
		}
		if t.resumed || cutAt.IsZero() {
			cutAt, wait = c.now(), 0
			_, _ = fmt.Fprintf(c.env.Err, "moor: reconnecting to %s…\n", c.box)
		}
		if t, err = c.redial(ctx, cutAt, &wait, &attach); err != nil {
			return err
		}
	}
}

// final is why a cut that err ended cannot be resumed, or nil when a redial may resume it.
func (c carrier) final(t *watched, err error) error {
	if t.said(resume.UnknownSession) {
		return fmt.Errorf("ssh: %s no longer keeps this connection", c.box)
	}
	if errors.Is(err, resume.ErrTooOld) || errors.Is(err, resume.ErrProtocol) || errors.Is(err, resume.ErrFrame) {
		return fmt.Errorf("ssh: %w", err)
	}
	return nil
}

// redial dials until the far side answers, raising the attach number and the wait each try, and gives up once the cut
// that began at cutAt has lasted sshGiveUpIn or the portal refuses for a reason waiting will not change.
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
		t, resp, err := c.dial(ctx)
		if err == nil {
			return &watched{ReadWriteCloser: t, r: t, done: func() { _, _ = fmt.Fprintln(c.env.Err, "moor: reconnected") }}, nil
		}
		if resp != nil && resp.StatusCode < http.StatusInternalServerError {
			return nil, sshRefusal(resp, err)
		}
	}
}

// watched is one transport to the relay, keeping the first bytes it reads: a resume frame there means the session
// came back (done runs then), and UnknownSession means the relay no longer has it.
type watched struct {
	io.ReadWriteCloser
	r       io.Reader
	head    []byte
	resumed bool
	done    func()
}

func (w *watched) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	if len(w.head) < len(resume.UnknownSession) {
		w.head = append(w.head, p[:min(n, len(resume.UnknownSession)-len(w.head))]...)
		if !w.resumed && len(w.head) > 0 && w.head[0] == byte(resume.TypeResume) {
			w.resumed = true
			if w.done != nil {
				w.done()
			}
		}
	}
	return n, err //nolint:wrapcheck // io.EOF must reach the reader as itself
}

func (w *watched) said(s string) bool { return strings.HasPrefix(string(w.head), s) }
