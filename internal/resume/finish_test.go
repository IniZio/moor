package resume

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func TestCleanFinishIsNilOnBothSides(t *testing.T) {
	id := NewID()
	a, b := NewSession(id, Config{}), NewSession(id, Config{})
	c1, c2 := net.Pipe()
	errs := make(chan error, 2)
	for s, c := range map[*Session]net.Conn{a: c1, b: c2} {
		go func() { errs <- s.Attach(c) }()
		go func() {
			_, _ = s.Write([]byte("bytes"))
			_ = s.Close()
			_, _ = io.ReadAll(s)
		}()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Errorf("Attach = %v, want nil", err)
		}
	}
}

func TestPeerGoneBeforeTheLastAckIsNil(t *testing.T) {
	s := NewSession(NewID(), Config{})
	c, _, done := peer(t, s, 0)
	_ = s.Close()
	mustRead(t, c)
	mustWrite(t, c, Frame{Type: TypeData, Seq: 1, Ack: 1, Payload: []byte("bye")})
	mustWrite(t, c, Frame{Type: TypeClose, Seq: 2, Ack: 1})
	_ = c.Close()
	if err := <-done; err != nil {
		t.Fatalf("Attach = %v, want nil", err)
	}
	if got, err := io.ReadAll(s); string(got) != "bye" || err != nil {
		t.Fatalf("read %q, %v after the finish", got, err)
	}
}

func TestPeerGoneBeforeAckingOursIsAnError(t *testing.T) {
	s := NewSession(NewID(), Config{})
	c, _, done := peer(t, s, 0)
	_ = s.Close()
	mustRead(t, c)
	mustWrite(t, c, Frame{Type: TypeClose, Seq: 1})
	_ = c.Close()
	if err := <-done; err == nil {
		t.Fatal("Attach = nil with our close unacknowledged")
	}
}

func TestLastAckIsWrittenBeforeTheTransportCloses(t *testing.T) {
	s := NewSession(NewID(), Config{})
	c, _, done := peer(t, s, 0)
	_ = s.Close()
	mustRead(t, c)
	mustWrite(t, c, Frame{Type: TypeClose, Seq: 1})
	_, _ = io.ReadAll(s)
	ack := make([]byte, HeaderSize)
	if _, err := io.ReadFull(c, ack[:1]); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, c, Frame{Type: TypeAck, Ack: 1})
	mustWrite(t, c, Frame{Type: TypeAck, Ack: 1})
	if _, err := io.ReadFull(c, ack[1:]); err != nil {
		t.Fatalf("the last ack was cut short: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Attach = %v, want nil", err)
	}
}

func TestResumeThatOnlyBringsTheLastAckFinishes(t *testing.T) {
	s := NewSession(NewID(), Config{})
	c, _, done := peer(t, s, 0)
	_ = s.Close()
	mustRead(t, c)
	mustWrite(t, c, Frame{Type: TypeClose, Seq: 1})
	_, _ = io.ReadAll(s)
	_ = c.Close()
	<-done
	_, open, done := peer(t, s, 1)
	if open.Ack != 1 {
		t.Fatalf("resume opening %+v, want ack 1", open)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Attach = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Attach still waits with nothing left to exchange")
	}
}

func TestAbortEndsReadWriteAndAttach(t *testing.T) {
	s := NewSession(NewID(), Config{BufferCap: 4})
	c, _, attach := peer(t, s, 0)
	_, _ = s.Write([]byte("full"))
	mustRead(t, c)
	read, wrote, again := make(chan error, 1), make(chan error, 1), make(chan error, 1)
	go func() { _, err := s.Read(make([]byte, 1)); read <- err }()
	go func() { _, err := s.Write([]byte("more")); wrote <- err }()
	s.Abort()
	s.Abort()
	late, _ := net.Pipe()
	go func() { again <- s.Attach(late) }()
	for name, end := range map[string]chan error{"Attach": attach, "Read": read, "Write": wrote, "later Attach": again} {
		select {
		case err := <-end:
			if !errors.Is(err, ErrAborted) {
				t.Errorf("%s = %v, want ErrAborted", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s still blocked after Abort", name)
		}
	}
	_ = s.Close()
	if s.unacked != nil || s.inq != nil || s.unackedBytes != 0 {
		t.Error("Abort kept the buffers")
	}
}
