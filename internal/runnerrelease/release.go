// Package runnerrelease checks a runner release: the tarball's name, the release key's signature on its sum line, its
// sha256, and the binary inside. The runner's self-update and the moor command's host add both check with it.
package runnerrelease

import (
	"archive/tar"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"strings"

	"github.com/IniZio/moor/internal/wire"
)

// Binary is the runner's name inside the release tarball.
const Binary = "moor-runner"

// keyText is the release key's public half, base64. Empty checks a release by the sha256 alone.
//
//go:embed release-key.pub
var keyText string

// Key is the built-in release key, nil when none is built in.
func Key() (ed25519.PublicKey, error) {
	s := strings.TrimSpace(keyText)
	if s == "" {
		return nil, nil
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("the built-in release key is not a base64 ed25519 public key")
	}
	return b, nil
}

// Admit checks that w names the tarball of its build for goos and goarch, and that key signed its sum line.
func Admit(key ed25519.PublicKey, w wire.Update, goos, goarch string) error {
	name := wire.RunnerAsset(w.Build, goos, goarch)
	if p, err := url.Parse(w.URL); err != nil || path.Base(p.Path) != name {
		return fmt.Errorf("%s is not the tarball %s", w.URL, name)
	}
	if key != nil && !ed25519.Verify(key, wire.SumLine(w.SHA256, name), w.Signature) {
		return fmt.Errorf("the checksum of build %s is not signed by the release key built into this runner", w.Build)
	}
	return nil
}

// SHA256Of is the sha256 of the file at p, in hex.
func SHA256Of(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", fmt.Errorf("checksum: %w", err)
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("checksum: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Unpack reads the tarball at tgz up to the runner binary and hands its bytes to keep.
func Unpack(tgz string, keep func(io.Reader) (string, error)) (string, error) {
	f, err := os.Open(tgz)
	if err != nil {
		return "", fmt.Errorf("unpack: %w", err)
	}
	defer func() { _ = f.Close() }()
	z, err := gzip.NewReader(f)
	if err != nil {
		return "", fmt.Errorf("unpack: %w", err)
	}
	tr := tar.NewReader(z)
	for {
		h, err := tr.Next()
		if err != nil {
			return "", fmt.Errorf("unpack: no %s in the tarball: %w", Binary, err)
		}
		if h.Name == Binary && h.Typeflag == tar.TypeReg {
			return keep(tr)
		}
	}
}
