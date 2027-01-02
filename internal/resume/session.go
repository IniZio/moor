package resume

import (
	"crypto/rand"
	"errors"
	"io"
	"sync"
	"time"
)

const DefaultBufferCap = 4 << 20

var (
	ErrClosed   = errors.New("resume: session closed for writing")
	ErrTooOld   = errors.New("resume: peer ack is older than the bytes kept")
	ErrProtocol = errors.New("resume: protocol violation")
	ErrSilent   = errors.New("resume: peer silent past the limit")
	ErrReplaced = errors.New("resume: replaced by a newer attach")
)

type Clock interface {
	Now() time.Time
	AfterFunc(d time.Duration, f func()) Timer
}

type Timer interface{ Stop() bool }

type realClock struct{}

func (realClock) Now() time.Time                            { return time.Now() }
func (realClock) AfterFunc(d time.Duration, f func()) Timer { return time.AfterFunc(d, f) }

// Config: Ping 0 sends no pings and never reports silence.
type Config struct {
	BufferCap int
	Ping      time.Duration
	Silence   time.Duration
	Clock     Clock
	Proof     func(ID) []byte
	Verify    func(id ID, proof []byte) error
}

type Session struct {
	id  ID
	cfg Config

	mu   sync.Mutex
	cond *sync.Cond

	unacked      []Frame
	unackedBytes int
	acked        uint64
	nextSeq      uint64
	localClosed  bool

	inSeq    uint64
	inq      []Frame
	consumed uint64
	eof      bool
	ackOwed  bool

	attached  bool
	cur       *attachment
	lastHeard time.Time
}

func NewID() ID {
	var id ID
	_, _ = rand.Read(id[:])
	return id
}

func NewSession(id ID, cfg Config) *Session {
	if cfg.BufferCap <= 0 {
		cfg.BufferCap = DefaultBufferCap
	}
	if cfg.Clock == nil {
		cfg.Clock = realClock{}
	}
	s := &Session{id: id, cfg: cfg, nextSeq: 1}
	s.cond = sync.NewCond(&s.mu)
	return s
}

func (s *Session) ID() ID { return s.id }

// Write blocks while the unacknowledged buffer is full.
func (s *Session) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		chunk := p[:min(len(p), MaxPayload, s.cfg.BufferCap)]
		s.mu.Lock()
		for !s.localClosed && s.unackedBytes > 0 && s.unackedBytes+len(chunk) > s.cfg.BufferCap {
			s.cond.Wait()
		}
		if s.localClosed {
			s.mu.Unlock()
			return n, ErrClosed
		}
		s.enqueueLocked(TypeData, append([]byte(nil), chunk...))
		s.mu.Unlock()
		n += len(chunk)
		p = p[len(chunk):]
	}
	return n, nil
}

// Close ends the outbound stream; the peer reads io.EOF after every byte.
func (s *Session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.localClosed {
		s.enqueueLocked(TypeClose, nil)
		s.localClosed = true
	}
	return nil
}

func (s *Session) enqueueLocked(t FrameType, p []byte) {
	s.unacked = append(s.unacked, Frame{Type: t, Seq: s.nextSeq, Payload: p})
	s.unackedBytes += len(p)
	s.nextSeq++
	s.cond.Broadcast()
}

func (s *Session) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.inq) == 0 && !s.eof {
		s.cond.Wait()
	}
	n := 0
	for len(s.inq) > 0 && n < len(p) {
		f := &s.inq[0]
		c := copy(p[n:], f.Payload)
		n += c
		f.Payload = f.Payload[c:]
		if len(f.Payload) > 0 {
			break
		}
		if f.Type == TypeClose {
			s.eof = true
		}
		s.consumed, s.ackOwed = f.Seq, true
		s.inq = s.inq[1:]
		s.cond.Broadcast()
	}
	if n == 0 && s.eof {
		return 0, io.EOF
	}
	return n, nil
}

func (s *Session) trimLocked(ack uint64) error {
	if ack >= s.nextSeq {
		return ErrProtocol
	}
	for len(s.unacked) > 0 && s.unacked[0].Seq <= ack {
		s.unackedBytes -= len(s.unacked[0].Payload)
		s.unacked = s.unacked[1:]
	}
	s.acked = max(s.acked, ack)
	s.cond.Broadcast()
	return nil
}

func (s *Session) receiveLocked(f Frame) error {
	switch {
	case f.Seq <= s.inSeq:
		return nil
	case f.Seq != s.inSeq+1:
		return ErrProtocol
	}
	s.inSeq = f.Seq
	s.inq = append(s.inq, f)
	s.cond.Broadcast()
	return nil
}

func (s *Session) doneLocked() bool {
	return s.localClosed && len(s.unacked) == 0 && s.eof && !s.ackOwed
}
