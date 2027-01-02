package resume

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestProofChecksOnlyForItsSessionBoxAndKey(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(priv)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	otherSigner, _ := ssh.NewSignerFromKey(other)
	id := NewID()
	proof, err := Prove(signer, id, 7, "t12.moor")
	if err != nil {
		t.Fatal(err)
	}
	if n, err := CheckProof(signer.PublicKey(), id, "t12.moor", proof); err != nil || n != 7 {
		t.Fatalf("got %d %v, want 7", n, err)
	}
	for name, check := range map[string]func() error{
		"other box":     func() error { _, err := CheckProof(signer.PublicKey(), id, "t13.moor", proof); return err },
		"other session": func() error { _, err := CheckProof(signer.PublicKey(), NewID(), "t12.moor", proof); return err },
		"other key":     func() error { _, err := CheckProof(otherSigner.PublicKey(), id, "t12.moor", proof); return err },
		"other number": func() error {
			p := append([]byte(nil), proof...)
			p[7] = 8
			_, err := CheckProof(signer.PublicKey(), id, "t12.moor", p)
			return err
		},
		"short": func() error { _, err := CheckProof(signer.PublicKey(), id, "t12.moor", proof[:5]); return err },
	} {
		if err := check(); !errors.Is(err, ErrProof) {
			t.Errorf("%s: err %v, want ErrProof", name, err)
		}
	}
}
