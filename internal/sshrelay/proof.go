package sshrelay

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"fmt"

	"golang.org/x/crypto/ssh"

	"github.com/IniZio/moor/internal/resume"
)

const proofContext = "moor-resume-v1"

type proof struct {
	N   uint64
	Box string
	Key []byte
	Sig []byte
}

func message(id resume.ID, n uint64, box string) []byte {
	m := append([]byte(proofContext), id[:]...)
	m = binary.BigEndian.AppendUint64(m, n)
	return append(m, box...)
}

// Proof is what a client's resume.Config.Proof returns for attach n of
// session id on the Box named box. n must rise on every attach.
func Proof(signer ssh.Signer, id resume.ID, n uint64, box string) ([]byte, error) {
	sig, err := signer.Sign(rand.Reader, message(id, n, box))
	if err != nil {
		return nil, fmt.Errorf("sshrelay: sign: %w", err)
	}
	return ssh.Marshal(proof{N: n, Box: box, Key: signer.PublicKey().Marshal(), Sig: ssh.Marshal(sig)}), nil
}

func verifyProof(id resume.ID, raw []byte) (proof, error) {
	var p proof
	var sig ssh.Signature
	if err := ssh.Unmarshal(raw, &p); err != nil {
		return p, fmt.Errorf("%w: %w", ErrRefused, err)
	}
	key, err := ssh.ParsePublicKey(p.Key)
	if err != nil {
		return p, fmt.Errorf("%w: %w", ErrRefused, err)
	}
	if err := ssh.Unmarshal(p.Sig, &sig); err != nil {
		return p, fmt.Errorf("%w: %w", ErrRefused, err)
	}
	if err := key.Verify(message(id, p.N, p.Box), &sig); err != nil {
		return p, fmt.Errorf("%w: %w", ErrRefused, err)
	}
	return p, nil
}

// parseOpening reads resume's opening payload: magic, version, session ID,
// then the proof.
func parseOpening(f resume.Frame) (resume.ID, []byte, error) {
	var id resume.ID
	p := f.Payload
	head := len(resume.Magic) + 1
	if (f.Type != resume.TypeHello && f.Type != resume.TypeResume) || len(p) < head+len(id) ||
		!bytes.Equal(p[:len(resume.Magic)], resume.Magic[:]) || p[len(resume.Magic)] != resume.Version {
		return id, nil, fmt.Errorf("not a version %d opening", resume.Version)
	}
	copy(id[:], p[head:])
	return id, p[head+len(id):], nil
}
