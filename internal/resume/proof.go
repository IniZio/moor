package resume

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"

	"golang.org/x/crypto/ssh"
)

// UnknownSession is what the relay writes in place of an opening when it keeps no session by the ID a client
// resumes. Its first byte is no frame type, so a client that reads it knows to stop redialling.
const UnknownSession = "session unknown\n"

var ErrProof = errors.New("resume: bad proof")

// ProofMessage is what a client signs to attach: "moor-resume-v1", the session ID, the attach number (u64, big
// endian) and the Box name the client dialled. The relay accepts only an attach number above the last it accepted.
func ProofMessage(id ID, attach uint64, box string) []byte {
	m := append([]byte("moor-resume-v1"), id[:]...)
	m = binary.BigEndian.AppendUint64(m, attach)
	return append(m, box...)
}

// Prove is a proof for Config.Proof: the attach number, then the ssh wire form of signer's signature over
// ProofMessage.
func Prove(signer ssh.Signer, id ID, attach uint64, box string) ([]byte, error) {
	sig, err := signer.Sign(rand.Reader, ProofMessage(id, attach, box))
	if err != nil {
		return nil, fmt.Errorf("resume: sign the proof: %w", err)
	}
	return append(binary.BigEndian.AppendUint64(nil, attach), ssh.Marshal(sig)...), nil
}

// CheckProof gives the attach number of a proof Prove made with key's private half for this session and Box.
func CheckProof(key ssh.PublicKey, id ID, box string, proof []byte) (uint64, error) {
	if len(proof) < 8 {
		return 0, fmt.Errorf("%w: %d bytes", ErrProof, len(proof))
	}
	attach := binary.BigEndian.Uint64(proof)
	var sig ssh.Signature
	if err := ssh.Unmarshal(proof[8:], &sig); err != nil {
		return 0, fmt.Errorf("%w: %w", ErrProof, err)
	}
	if err := key.Verify(ProofMessage(id, attach, box), &sig); err != nil {
		return 0, fmt.Errorf("%w: %w", ErrProof, err)
	}
	return attach, nil
}

// OpeningID is the session ID in the payload of a hello or resume frame.
func OpeningID(f Frame) (ID, error) {
	if f.Type != TypeHello && f.Type != TypeResume {
		return ID{}, fmt.Errorf("%w: type %d is no opening", ErrFrame, f.Type)
	}
	id, _, err := parseOpening(f.Payload)
	return id, err
}
