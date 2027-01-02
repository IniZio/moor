// Package sshrelay is the far end of a resumable Box ssh. It runs in the Box
// beside sshd, keeps one TCP connection to sshd per session, and lets a client
// that lost its transport attach again where it stopped.
//
// Data shapes:
//
//   - Transport: the relay writes resume.Banner, then reads the client's
//     opening (hello creates a session, resume finds one) and checks its
//     resume.Proof. A refusal is a close frame whose payload says why.
//   - session: the public key and Box name recorded at create, the highest
//     attach number accepted, how many transports are attached, when it lost
//     its last one, when sshd closed, and the awake time it has spent detached,
//     in all and since sshd closed.
package sshrelay

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/resume"
)

const (
	DefaultKeep = 12 * time.Hour
	// Linger is the awake time a detached session lasts once sshd has closed:
	// a client that was cut can still resume and read the last bytes, and one
	// that ssh killed does not hold its slot.
	Linger      = time.Minute
	DefaultTick = time.Minute
	DefaultMax  = 16
	Ping        = 15 * time.Second
	Silence     = 45 * time.Second
)

var (
	ErrUnknown  = errors.New("session unknown")
	ErrExists   = errors.New("session exists")
	ErrFull     = errors.New("too many sessions")
	ErrReplayed = errors.New("attach number did not rise")
	ErrRefused  = errors.New("proof refused")
	errOpening  = errors.New("not an opening")
)

type Config struct {
	Target string
	Clock  resume.Clock
	Keep   time.Duration
	Tick   time.Duration
	Max    int
	Log    *slog.Logger
}

type Relay struct {
	cfg Config

	mu       sync.Mutex
	sessions map[resume.ID]*session
	lastTick time.Time

	onDetach  func()
	onPumpEnd func()
}

type session struct {
	s          *resume.Session
	sshd       net.Conn
	key        []byte
	box        string
	attach     uint64
	attached   int
	detachedAt time.Time
	sshdClosed time.Time
	away       time.Duration
	lingered   time.Duration
}

func New(cfg Config) *Relay {
	if cfg.Clock == nil {
		cfg.Clock = realClock{}
	}
	cfg.Keep = cmp(cfg.Keep, DefaultKeep)
	cfg.Tick = cmp(cfg.Tick, DefaultTick)
	if cfg.Max <= 0 {
		cfg.Max = DefaultMax
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	r := &Relay{cfg: cfg, sessions: map[resume.ID]*session{}, lastTick: cfg.Clock.Now()}
	cfg.Clock.AfterFunc(cfg.Tick, r.tick)
	return r
}

func cmp(d, def time.Duration) time.Duration {
	if d <= 0 {
		return def
	}
	return d
}

func (r *Relay) Serve(ln net.Listener) error {
	for {
		c, err := ln.Accept()
		if err != nil {
			return fmt.Errorf("sshrelay: accept: %w", err)
		}
		go r.handle(c)
	}
}

type transport struct {
	io.Reader
	io.Writer
	io.Closer
}

// handle writes the banner and peeks the opening, then hands Attach the
// peeked bytes and the rest of the connection, so Attach reads the opening
// itself and sends the relay's only once the proof has passed.
func (r *Relay) handle(c net.Conn) {
	if _, err := io.WriteString(c, resume.Banner); err != nil {
		_ = c.Close()
		return
	}
	var peeked bytes.Buffer
	f, err := resume.ReadFrame(io.TeeReader(c, &peeked))
	if err != nil {
		_ = c.Close()
		return
	}
	sess, err := r.admit(f)
	if err != nil {
		r.cfg.Log.Info("sshrelay: refused", "err", err)
		_ = resume.WriteFrame(c, resume.Frame{Type: resume.TypeClose, Payload: []byte(err.Error())})
		_ = c.Close()
		return
	}
	_ = sess.s.Attach(transport{io.MultiReader(&peeked, c), c, c})
	r.mu.Lock()
	sess.attached--
	sess.detachedAt = r.cfg.Clock.Now()
	r.mu.Unlock()
	if r.onDetach != nil {
		r.onDetach()
	}
}

func (r *Relay) admit(f resume.Frame) (*session, error) {
	id, raw, err := resume.ReadOpening(f)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errOpening, err)
	}
	p, err := resume.CheckProof(id, raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRefused, err)
	}
	if f.Type == resume.TypeHello {
		return r.create(id, p)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	sess := r.sessions[id]
	switch {
	case sess == nil:
		return nil, ErrUnknown
	case !bytes.Equal(sess.key, p.Key) || sess.box != p.Box:
		return nil, ErrRefused
	case p.Attach <= sess.attach:
		return nil, ErrReplayed
	}
	sess.attach = p.Attach
	sess.attached++
	sess.away, sess.lingered = 0, 0
	return sess, nil
}

func (r *Relay) create(id resume.ID, p resume.Proof) (*session, error) {
	r.mu.Lock()
	_, err := r.roomLocked(id)
	r.mu.Unlock()
	if err != nil {
		return nil, err
	}
	sshd, err := net.DialTimeout("tcp", r.cfg.Target, 5*time.Second)
	if err != nil {
		return nil, fmt.Errorf("dial sshd: %w", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	evict, err := r.roomLocked(id)
	if err != nil {
		_ = sshd.Close()
		return nil, err
	}
	if evict != nil {
		r.cfg.Log.Info("sshrelay: detached session dropped for a new one", "box", evict.box)
		r.dropLocked(evict)
	}
	s := resume.NewSession(id, resume.Config{Ping: Ping, Silence: Silence, Clock: r.cfg.Clock})
	sess := &session{s: s, sshd: sshd, key: p.Key, box: p.Box, attach: p.Attach, attached: 1}
	r.sessions[id] = sess
	go func() {
		_, _ = io.Copy(sshd, s)
		if tc, ok := sshd.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		r.pumpEnded()
	}()
	go func() {
		_, _ = io.Copy(s, sshd)
		r.mu.Lock()
		sess.sshdClosed = r.cfg.Clock.Now()
		r.mu.Unlock()
		_ = s.Close()
		r.pumpEnded()
	}()
	return sess, nil
}

func (r *Relay) pumpEnded() {
	if r.onPumpEnd != nil {
		r.onPumpEnd()
	}
}

// roomLocked checks that a new session id fits. When the table is full it
// returns the session detached longest, which must make way.
func (r *Relay) roomLocked(id resume.ID) (evict *session, err error) {
	if r.sessions[id] != nil {
		return nil, ErrExists
	}
	if len(r.sessions) < r.cfg.Max {
		return nil, nil
	}
	for _, sess := range r.sessions {
		if sess.attached == 0 && (evict == nil || sess.detachedAt.Before(evict.detachedAt)) {
			evict = sess
		}
	}
	if evict == nil {
		return nil, ErrFull
	}
	return evict, nil
}

func (r *Relay) dropLocked(sess *session) {
	if r.sessions[sess.s.ID()] == sess {
		delete(r.sessions, sess.s.ID())
	}
	_ = sess.sshd.Close()
	sess.s.Abort()
}

// tick counts awake time spent detached. A tick that lands far past its time
// means the Box was paused, so that gap does not count.
func (r *Relay) tick() {
	now := r.cfg.Clock.Now()
	r.mu.Lock()
	last := r.lastTick
	r.lastTick = now
	if now.Sub(last) <= 2*r.cfg.Tick {
		for _, sess := range r.sessions {
			if sess.attached == 0 {
				r.ageLocked(sess, last, now)
			}
		}
	}
	r.mu.Unlock()
	r.cfg.Clock.AfterFunc(r.cfg.Tick, r.tick)
}

// ageLocked adds the part of last..now that sess spent detached, and drops it
// once it has used up its time.
func (r *Relay) ageLocked(sess *session, last, now time.Time) {
	from := later(last, sess.detachedAt)
	sess.away += now.Sub(from)
	if !sess.sshdClosed.IsZero() {
		sess.lingered += now.Sub(later(from, sess.sshdClosed))
	}
	if sess.away >= r.cfg.Keep || sess.lingered >= Linger {
		r.cfg.Log.Info("sshrelay: detached session expired", "box", sess.box, "sshd_closed", !sess.sshdClosed.IsZero())
		r.dropLocked(sess)
	}
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

type realClock struct{}

func (realClock) Now() time.Time                                   { return time.Now() }
func (realClock) AfterFunc(d time.Duration, f func()) resume.Timer { return time.AfterFunc(d, f) }
