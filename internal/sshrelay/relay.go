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
//     attach number accepted, how many transports are attached, and the awake
//     time it has spent detached.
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

	onDetach func()
}

type session struct {
	s        *resume.Session
	sshd     net.Conn
	key      []byte
	box      string
	attach   uint64
	attached int
	detached time.Duration
	pumps    int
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
	err = sess.s.Attach(transport{io.MultiReader(&peeked, c), c, c})
	r.mu.Lock()
	sess.attached--
	if err == nil || sess.pumps == 2 {
		r.dropLocked(sess)
	}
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
	sess.detached = 0
	return sess, nil
}

func (r *Relay) create(id resume.ID, p resume.Proof) (*session, error) {
	if err := r.roomFor(id); err != nil {
		return nil, err
	}
	sshd, err := net.DialTimeout("tcp", r.cfg.Target, 5*time.Second)
	if err != nil {
		return nil, fmt.Errorf("dial sshd: %w", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.roomForLocked(id); err != nil {
		_ = sshd.Close()
		return nil, err
	}
	s := resume.NewSession(id, resume.Config{Ping: Ping, Silence: Silence, Clock: r.cfg.Clock})
	sess := &session{s: s, sshd: sshd, key: p.Key, box: p.Box, attach: p.Attach, attached: 1}
	r.sessions[id] = sess
	go func() {
		_, _ = io.Copy(sshd, s)
		if tc, ok := sshd.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		r.pumped(sess)
	}()
	go func() {
		_, _ = io.Copy(s, sshd)
		_ = s.Close()
		r.pumped(sess)
	}()
	return sess, nil
}

// pumped counts a direction between the session and sshd that has ended.
// With both ended, the session drops when its transport does, even if that
// transport failed before the last ack.
func (r *Relay) pumped(sess *session) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sess.pumps++
}

func (r *Relay) roomFor(id resume.ID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.roomForLocked(id)
}

func (r *Relay) roomForLocked(id resume.ID) error {
	switch {
	case r.sessions[id] != nil:
		return ErrExists
	case len(r.sessions) >= r.cfg.Max:
		return ErrFull
	}
	return nil
}

func (r *Relay) dropLocked(sess *session) {
	if r.sessions[sess.s.ID()] == sess {
		delete(r.sessions, sess.s.ID())
	}
	_ = sess.sshd.Close()
	_ = sess.s.Close()
}

// tick counts awake time spent detached. A tick that lands far past its
// time means the Box was paused, so the gap counts as one tick.
func (r *Relay) tick() {
	now := r.cfg.Clock.Now()
	r.mu.Lock()
	gap := now.Sub(r.lastTick)
	r.lastTick = now
	if gap > 2*r.cfg.Tick {
		gap = r.cfg.Tick
	}
	for _, sess := range r.sessions {
		if sess.attached > 0 {
			continue
		}
		sess.detached += gap
		if sess.detached >= r.cfg.Keep {
			r.cfg.Log.Info("sshrelay: detached session expired", "box", sess.box)
			r.dropLocked(sess)
		}
	}
	r.mu.Unlock()
	r.cfg.Clock.AfterFunc(r.cfg.Tick, r.tick)
}

type realClock struct{}

func (realClock) Now() time.Time                                   { return time.Now() }
func (realClock) AfterFunc(d time.Duration, f func()) resume.Timer { return time.AfterFunc(d, f) }
