package resume

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"

	"golang.org/x/crypto/ssh"
)

const proofContext = "moor-resume-v1"

var ErrProof = errors.New("resume: bad proof")

// Proof is the opaque part of an opening between moor ssh and a Box's relay: an
// ssh signature over proofContext, the session ID, Attach (big endian) and Box.
// Attach rises on every opening, so the relay can refuse a replayed one.
type Proof struct {
	Attach uint64
	Box    string
	Key    []byte
	Sig    []byte
}

func proofMessage(id ID, attach uint64, box string) []byte {
	m := append([]byte(proofContext), id[:]...)
	m = binary.BigEndian.AppendUint64(m, attach)
	return append(m, box...)
}

// Prove signs attach number attach of session id on the Box named box.
func Prove(signer ssh.Signer, id ID, attach uint64, box string) ([]byte, error) {
	sig, err := signer.Sign(rand.Reader, proofMessage(id, attach, box))
	if err != nil {
		return nil, fmt.Errorf("resume: sign the proof: %w", err)
	}
	return ssh.Marshal(Proof{Attach: attach, Box: box, Key: signer.PublicKey().Marshal(), Sig: ssh.Marshal(sig)}), nil
}

// CheckProof reads a proof and checks its signature by the key it carries. The
// caller still compares Key, Box and Attach with what the session recorded.
func CheckProof(id ID, raw []byte) (Proof, error) {
	var p Proof
	if err := ssh.Unmarshal(raw, &p); err != nil {
		return Proof{}, fmt.Errorf("%w: %w", ErrProof, err)
	}
	key, err := ssh.ParsePublicKey(p.Key)
	if err != nil {
		return Proof{}, fmt.Errorf("%w: %w", ErrProof, err)
	}
	var sig ssh.Signature
	if err := ssh.Unmarshal(p.Sig, &sig); err != nil {
		return Proof{}, fmt.Errorf("%w: %w", ErrProof, err)
	}
	if err := key.Verify(proofMessage(id, p.Attach, p.Box), &sig); err != nil {
		return Proof{}, fmt.Errorf("%w: %w", ErrProof, err)
	}
	return p, nil
}

// ReadOpening is the session ID and proof of a hello or resume frame.
func ReadOpening(f Frame) (ID, []byte, error) {
	if f.Type != TypeHello && f.Type != TypeResume {
		return ID{}, nil, fmt.Errorf("%w: type %d is no opening", ErrFrame, f.Type)
	}
	return parseOpening(f.Payload)
}
