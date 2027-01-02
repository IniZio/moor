// Package resume keeps one byte stream alive across transport cuts.
//
// Data shapes:
//
//   - Frame: a fixed 21-byte header (type u8, seq u64, ack u64, length u32,
//     big endian) and at most MaxPayload bytes. Data and close frames take the
//     next outbound seq, starting at 1. Every frame's ack is the highest
//     inbound seq the application has consumed.
//   - Opening (hello on a Session's first Attach, resume after): Magic,
//     Version, the 16-byte session ID, then an opaque proof.
//   - Session: the data frames sent but not yet acknowledged (at most
//     BufferCap payload bytes), the last inbound seq received, the inbound
//     frames not yet read, whether an ack is owed, and the last ack written.
//
// Each side opens with its ack, then resends every unacknowledged frame past
// the peer's ack. A receiver drops a seq it already has.
package resume

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

type FrameType uint8

const (
	TypeData FrameType = iota + 1
	TypeAck
	TypeHello
	TypeResume
	TypePing
	TypeClose
)

const (
	HeaderSize = 21
	MaxPayload = 32 << 10
	Version    = 1
)

var Magic = [4]byte{'m', 'r', 's', 'm'}

// Banner is what a relay writes first on every transport, before either side
// opens. It is as long as "SSH-2.0-", so a client tells a relay from a bare
// sshd by the first 8 bytes without having sent any.
const Banner = "MOOR-R1\n"

type ID [16]byte

type Frame struct {
	Type    FrameType
	Seq     uint64
	Ack     uint64
	Payload []byte
}

var ErrFrame = errors.New("resume: bad frame")

func WriteFrame(w io.Writer, f Frame) error {
	buf := make([]byte, HeaderSize+len(f.Payload))
	buf[0] = byte(f.Type)
	binary.BigEndian.PutUint64(buf[1:], f.Seq)
	binary.BigEndian.PutUint64(buf[9:], f.Ack)
	binary.BigEndian.PutUint32(buf[17:], uint32(len(f.Payload)))
	copy(buf[HeaderSize:], f.Payload)
	if _, err := w.Write(buf); err != nil {
		return fmt.Errorf("resume: write frame: %w", err)
	}
	return nil
}

func ReadFrame(r io.Reader) (Frame, error) {
	var h [HeaderSize]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return Frame{}, fmt.Errorf("resume: read header: %w", err)
	}
	f := Frame{Type: FrameType(h[0]), Seq: binary.BigEndian.Uint64(h[1:]), Ack: binary.BigEndian.Uint64(h[9:])}
	n := binary.BigEndian.Uint32(h[17:])
	if f.Type < TypeData || f.Type > TypeClose || n > MaxPayload {
		return Frame{}, fmt.Errorf("%w: type %d length %d", ErrFrame, f.Type, n)
	}
	f.Payload = make([]byte, n)
	if _, err := io.ReadFull(r, f.Payload); err != nil {
		return Frame{}, fmt.Errorf("resume: read payload: %w", err)
	}
	return f, nil
}

func openingPayload(id ID, proof []byte) []byte {
	return append(append(append(Magic[:len(Magic):len(Magic)], Version), id[:]...), proof...)
}

func parseOpening(p []byte) (ID, []byte, error) {
	var id ID
	if len(p) < 5+len(id) || !bytes.Equal(p[:4], Magic[:]) || p[4] != Version {
		return id, nil, fmt.Errorf("%w: not a version %d opening", ErrFrame, Version)
	}
	copy(id[:], p[5:])
	return id, p[5+len(id):], nil
}
