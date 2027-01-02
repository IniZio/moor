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
	ErrAborted  = errors.New("resume: session aborted")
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

	inSeq      uint64
	inq        []Frame
	peerClosed bool
	consumed   uint64
	eof        bool
	ackOwed    bool
	ackWritten uint64

	aborted   bool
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
		for !s.aborted && !s.localClosed && s.unackedBytes > 0 && s.unackedBytes+len(chunk) > s.cfg.BufferCap {
			s.cond.Wait()
		}
		if s.aborted || s.localClosed {
			err := ErrClosed
			if s.aborted {
				err = ErrAborted
			}
			s.mu.Unlock()
			return n, err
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
	if !s.localClosed && !s.aborted {
		s.enqueueLocked(TypeClose, nil)
		s.localClosed = true
	}
	return nil
}

// Abort ends the session now: Read, Write and Attach return ErrAborted, and
// bytes not yet read or acknowledged are dropped.
func (s *Session) Abort() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.aborted = true
	s.unacked, s.unackedBytes, s.inq = nil, 0, nil
	if s.cur != nil {
		s.cur.failLocked(ErrAborted)
	}
	s.cond.Broadcast()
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
	if err := s.awaitInputLocked(); err != nil {
		return 0, err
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

func (s *Session) awaitInputLocked() error {
	for !s.aborted && len(s.inq) == 0 && !s.eof {
		s.cond.Wait()
	}
	if s.aborted {
		return ErrAborted
	}
	return nil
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
	s.peerClosed = s.peerClosed || f.Type == TypeClose
	s.inq = append(s.inq, f)
	s.cond.Broadcast()
	return nil
}

// settledLocked reports that this side needs nothing more from the peer: it
// holds every byte the peer sent, and the peer consumed every byte it sent. The
// peer may still wait for the last ack.
func (s *Session) settledLocked() bool {
	return !s.aborted && s.localClosed && len(s.unacked) == 0 && s.peerClosed
}

// doneLocked reports that the last ack is written too, so the peer needs
// nothing more either and the transport can close.
func (s *Session) doneLocked() bool {
	return s.settledLocked() && s.eof && s.ackWritten == s.consumed
}
