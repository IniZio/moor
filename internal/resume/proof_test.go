package resume

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestProofChecksOnlyForItsSessionAndContents(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	id := NewID()
	raw, err := Prove(signer, id, 7, "t12.moor")
	if err != nil {
		t.Fatal(err)
	}
	p, err := CheckProof(id, raw)
	if err != nil || p.Attach != 7 || p.Box != "t12.moor" || string(p.Key) != string(signer.PublicKey().Marshal()) {
		t.Fatalf("CheckProof = %+v, %v", p, err)
	}
	raised, renamed := p, p
	raised.Attach = 8
	renamed.Box = "t13.moor"
	for name, c := range map[string]struct {
		id  ID
		raw []byte
	}{
		"another session": {NewID(), raw},
		"raised number":   {id, ssh.Marshal(raised)},
		"another Box":     {id, ssh.Marshal(renamed)},
		"cut short":       {id, raw[:5]},
	} {
		if _, err := CheckProof(c.id, c.raw); !errors.Is(err, ErrProof) {
			t.Errorf("%s: err = %v, want ErrProof", name, err)
		}
	}
}

func TestACloseInPlaceOfAnOpeningIsARefusal(t *testing.T) {
	a, b := net.Pipe()
	go func() {
		_, _ = ReadFrame(b)
		_ = WriteFrame(b, Frame{Type: TypeClose, Payload: []byte("session unknown")})
	}()
	err := NewSession(NewID(), Config{}).Attach(a)
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "session unknown") {
		t.Fatalf("Attach = %v, want ErrRefused with its reason", err)
	}
}
