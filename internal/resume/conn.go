package resume

import (
	"errors"
	"fmt"
	"io"
)

var errDone = errors.New("resume: done")

// ErrRefused is a close frame in place of the peer's opening. Its payload says
// why, and a later Attach will be refused too.
var ErrRefused = errors.New("resume: refused")

type attachment struct {
	s        *Session
	t        io.ReadWriteCloser
	err      error
	opened   bool
	sent     uint64
	pingOwed bool
	timer    Timer
}

// Attach runs the session over t until t fails, the peer falls silent, or
// both directions are closed and acknowledged. A later Attach on a new
// transport resumes where this one stopped.
//
// It returns nil once this side needs nothing more from the peer, even if t
// failed before the last ack went out. Read may still have bytes to return, and
// the peer may have to attach again to learn that its last bytes arrived.
func (s *Session) Attach(t io.ReadWriteCloser) error {
	a, open, err := s.begin(t)
	if err != nil {
		_ = t.Close()
		return err
	}

	var proof []byte
	if s.cfg.Proof != nil {
		proof = s.cfg.Proof(s.id)
	}
	open.Payload = openingPayload(s.id, proof)
	wrote := make(chan struct{})
	go func() {
		defer close(wrote)
		if err := WriteFrame(t, open); err != nil {
			a.fail(err)
			return
		}
		a.wrote(open.Ack)
		a.writeLoop()
	}()
	a.fail(a.readLoop())
	<-wrote

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == a {
		s.cur = nil
	}
	if errors.Is(a.err, errDone) || (a.opened && s.settledLocked()) {
		return nil
	}
	return a.err
}

// begin makes t the session's transport and returns its opening, still without
// the payload.
func (s *Session) begin(t io.ReadWriteCloser) (*attachment, Frame, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.aborted {
		return nil, Frame{}, ErrAborted
	}
	if s.cur != nil {
		s.cur.failLocked(ErrReplaced)
	}
	a := &attachment{s: s, t: t}
	s.cur = a
	s.lastHeard = s.cfg.Clock.Now()
	open := Frame{Type: TypeHello, Ack: s.consumed}
	if s.attached {
		open.Type = TypeResume
	}
	s.attached = true
	if s.cfg.Ping > 0 {
		a.timer = s.cfg.Clock.AfterFunc(s.cfg.Ping, a.tick)
	}
	return a, open, nil
}

func (a *attachment) fail(err error) {
	a.s.mu.Lock()
	a.failLocked(err)
	a.s.mu.Unlock()
}

func (a *attachment) failLocked(err error) {
	if a.err != nil {
		return
	}
	a.err = err
	if a.timer != nil {
		a.timer.Stop()
	}
	_ = a.t.Close()
	a.s.cond.Broadcast()
}

func (a *attachment) tick() {
	s := a.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if a.err != nil {
		return
	}
	if s.cfg.Silence > 0 && s.cfg.Clock.Now().Sub(s.lastHeard) >= s.cfg.Silence {
		a.failLocked(ErrSilent)
		return
	}
	a.pingOwed = true
	a.timer = s.cfg.Clock.AfterFunc(s.cfg.Ping, a.tick)
	s.cond.Broadcast()
}

func (a *attachment) readLoop() error {
	if err := a.readOpening(); err != nil {
		return err
	}
	for {
		f, err := ReadFrame(a.t)
		if err != nil {
			return err
		}
		a.s.mu.Lock()
		err = a.handleLocked(f)
		a.s.mu.Unlock()
		if err != nil {
			return err
		}
	}
}

func (a *attachment) readOpening() error {
	s := a.s
	f, err := ReadFrame(a.t)
	if err != nil {
		return err
	}
	if f.Type == TypeClose {
		return fmt.Errorf("%w: %s", ErrRefused, f.Payload)
	}
	if f.Type != TypeHello && f.Type != TypeResume {
		return fmt.Errorf("%w: opened with type %d", ErrProtocol, f.Type)
	}
	id, proof, err := parseOpening(f.Payload)
	if err != nil {
		return err
	}
	if id != s.id {
		return fmt.Errorf("%w: session id mismatch", ErrProtocol)
	}
	if s.cfg.Verify != nil {
		if err := s.cfg.Verify(id, proof); err != nil {
			return fmt.Errorf("resume: verify: %w", err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return a.openLocked(f.Ack)
}

// openLocked takes up the stream from the ack in the peer's opening.
func (a *attachment) openLocked(ack uint64) error {
	s := a.s
	if a.err != nil {
		return a.err
	}
	if ack < s.acked {
		return fmt.Errorf("%w: peer ack %d, kept from %d", ErrTooOld, ack, s.acked+1)
	}
	a.sent, a.opened = ack, true
	s.lastHeard = s.cfg.Clock.Now()
	if err := s.trimLocked(ack); err != nil {
		return err
	}
	if s.doneLocked() {
		return errDone
	}
	return nil
}

func (a *attachment) handleLocked(f Frame) error {
	s := a.s
	if a.err != nil {
		return a.err
	}
	s.lastHeard = s.cfg.Clock.Now()
	if err := s.trimLocked(f.Ack); err != nil {
		return err
	}
	switch f.Type {
	case TypeData, TypeClose:
		if err := s.receiveLocked(f); err != nil {
			return err
		}
	case TypePing:
		s.ackOwed = true
		s.cond.Broadcast()
	case TypeAck:
	case TypeHello, TypeResume:
		return fmt.Errorf("%w: opening type %d after opening", ErrProtocol, f.Type)
	}
	if s.doneLocked() {
		return errDone
	}
	return nil
}

func (a *attachment) writeLoop() {
	for {
		batch, ok := a.nextBatch()
		if !ok {
			return
		}
		for _, f := range batch {
			if err := WriteFrame(a.t, f); err != nil {
				a.fail(err)
				return
			}
		}
		a.wrote(batch[len(batch)-1].Ack)
	}
}

// wrote records that ack reached the transport, which may finish the session.
func (a *attachment) wrote(ack uint64) {
	s := a.s
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ackWritten = max(s.ackWritten, ack)
	if a.opened && s.doneLocked() {
		a.failLocked(errDone)
	}
}

func (a *attachment) hasWorkLocked() bool {
	s := a.s
	return a.opened && (s.nextSeq-1 > a.sent || s.ackOwed || a.pingOwed)
}

// nextBatch waits for frames to send: data past what this transport sent,
// else a bare ack, plus a ping when one is due.
func (a *attachment) nextBatch() ([]Frame, bool) {
	s := a.s
	s.mu.Lock()
	defer s.mu.Unlock()
	for a.err == nil && !a.hasWorkLocked() {
		s.cond.Wait()
	}
	if a.err != nil {
		return nil, false
	}
	var batch []Frame
	for _, f := range s.unacked {
		if f.Seq > a.sent {
			f.Ack = s.consumed
			batch = append(batch, f)
		}
	}
	if len(batch) == 0 && s.ackOwed {
		batch = append(batch, Frame{Type: TypeAck, Ack: s.consumed})
	}
	if a.pingOwed {
		batch = append(batch, Frame{Type: TypePing, Ack: s.consumed})
	}
	a.sent = max(a.sent, s.nextSeq-1)
	s.ackOwed, a.pingOwed = false, false
	return batch, true
}
