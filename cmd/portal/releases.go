package main

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/machine"
	"github.com/IniZio/moor/internal/wire"
)

// releases names this portal's build to each runner of another build. The sha256 and signature come from the files
// published beside each tarball, read once per platform.
type releases struct {
	base, build string
	http        *http.Client
	mu          sync.Mutex
	known       map[string]wire.Update
}

func newReleases(base, build string, client *http.Client) *releases {
	return &releases{base: base, build: build, http: client, known: map[string]wire.Update{}}
}

const maxSumFile = 4 << 10

func (rs *releases) Update(ctx context.Context, p machine.Peer) (wire.Update, string, bool) {
	switch {
	case p.Build == rs.build:
		return wire.Update{}, "", false
	case p.OS == "" || p.Arch == "":
		return wire.Update{}, fmt.Sprintf("Build %s cannot update itself: install build %s on this machine once by hand", p.Build, rs.build), false
	}
	u, err := rs.lookup(ctx, p.OS, p.Arch)
	if err != nil {
		return wire.Update{}, fmt.Sprintf("Not updated to %s: %v", rs.build, err), false
	}
	return u, "", true
}

func (rs *releases) lookup(ctx context.Context, os, arch string) (wire.Update, error) {
	key := os + "/" + arch
	rs.mu.Lock()
	u, ok := rs.known[key]
	rs.mu.Unlock()
	if ok {
		return u, nil
	}
	name := wire.RunnerAsset(rs.build, os, arch)
	u = wire.Update{Build: rs.build, URL: rs.base + "/v" + rs.build + "/" + name}
	sumFile, err := rs.get(ctx, u.URL+".sha256")
	if err != nil {
		return wire.Update{}, err
	}
	if u.SHA256, err = parseSum(sumFile, name); err != nil {
		return wire.Update{}, err
	}
	sig, err := rs.get(ctx, u.URL+".sha256.sig")
	switch {
	case errors.Is(err, errNotPublished):
	case err != nil:
		return wire.Update{}, err
	case len(sig) != ed25519.SignatureSize:
		return wire.Update{}, fmt.Errorf("the signature file of %s is not one ed25519 signature", name)
	default:
		u.Signature = sig
	}
	rs.mu.Lock()
	rs.known[key] = u
	rs.mu.Unlock()
	return u, nil
}

var errNotPublished = errors.New("not published")

func (rs *releases) get(ctx context.Context, url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", url, err)
	}
	resp, err := rs.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("read %s: %w", url, errNotPublished)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("read %s: %s", url, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxSumFile))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", url, err)
	}
	return b, nil
}

// parseSum takes only the exact sum line of name, since the release key signs that line and the runner checks it.
func parseSum(file []byte, name string) (string, error) {
	sum, _, _ := strings.Cut(string(file), " ")
	if b, err := hex.DecodeString(sum); err != nil || len(b) != 32 || string(wire.SumLine(sum, name)) != string(file) {
		return "", fmt.Errorf("the checksum file of %s is not one sha256sum line for it", name)
	}
	return sum, nil
}
