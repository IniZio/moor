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

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/machine"
	"github.com/IniZio/moor/internal/runnerrelease"
	"github.com/IniZio/moor/internal/web"
	"github.com/IniZio/moor/internal/wire"
)

// releases names this portal's build to each runner of another build, unless the runner's content is the one this
// release holds. The sha256, signature and content come from the files published beside each tarball, read once per
// platform.
type releases struct {
	base, build string
	http        *http.Client
	mu          sync.Mutex
	known       map[string]published
	// key is the release key built into the portal, nil when none is.
	key func() (ed25519.PublicKey, error)
}

// published is a release's runner for one platform. content is empty for a release that publishes none.
type published struct {
	update  wire.Update
	content string
}

func newReleases(base, build string, client *http.Client) *releases {
	return &releases{base: base, build: build, http: client, known: map[string]published{}, key: runnerrelease.Key}
}

const maxSumFile = 4 << 10

func (rs *releases) Update(ctx context.Context, p machine.Peer) (wire.Update, string, bool) {
	switch {
	case p.Build == rs.build, p.Provider == domain.ProviderKube:
		return wire.Update{}, "", false
	case p.OS == "" || p.Arch == "":
		return wire.Update{}, fmt.Sprintf("Build %s cannot update itself: install build %s on this host once by hand", p.Build, rs.build), false
	}
	r, err := rs.lookup(ctx, p.OS, p.Arch)
	if err != nil {
		return wire.Update{}, fmt.Sprintf("Not updated to %s: %v", rs.build, err), false
	}
	if p.Content != "" && p.Content == r.content {
		return wire.Update{}, "", false
	}
	return r.update, "", true
}

// Release is the update for a host of os and arch, which moor host add fetches before the host has a runner.
func (rs *releases) Release(ctx context.Context, os, arch string) (wire.Update, error) {
	r, err := rs.lookup(ctx, os, arch)
	return r.update, err
}

// Signed is the release for os and arch once the release key built into this portal is known to have signed its sum line.
func (rs *releases) Signed(ctx context.Context, os, arch string) (wire.Update, error) {
	key, err := rs.key()
	switch {
	case err != nil:
		return wire.Update{}, err
	case key == nil:
		return wire.Update{}, errors.New("this portal has no release key built in to check its runner release with")
	}
	u, err := rs.Release(ctx, os, arch)
	if err != nil {
		return wire.Update{}, err
	}
	if err := runnerrelease.Admit(key, u, os, arch); err != nil {
		return wire.Update{}, err //nolint:wrapcheck // the check's own words
	}
	return u, nil
}

// Asset is where this build's tarball for os and arch is.
func (rs *releases) Asset(os, arch string) string {
	return rs.base + "/v" + rs.build + "/" + wire.RunnerAsset(rs.build, os, arch)
}

func (rs *releases) lookup(ctx context.Context, os, arch string) (published, error) {
	key := os + "/" + arch
	rs.mu.Lock()
	r, ok := rs.known[key]
	rs.mu.Unlock()
	if ok {
		return r, nil
	}
	name := wire.RunnerAsset(rs.build, os, arch)
	u := wire.Update{Build: rs.build, URL: rs.Asset(os, arch)}
	sumFile, err := rs.get(ctx, u.URL+".sha256")
	if err != nil {
		return published{}, err
	}
	if u.SHA256, err = parseSum(sumFile, name); err != nil {
		return published{}, err
	}
	sig, err := rs.get(ctx, u.URL+".sha256.sig")
	switch {
	case errors.Is(err, errNotPublished):
	case err != nil:
		return published{}, err
	case len(sig) != ed25519.SignatureSize:
		return published{}, fmt.Errorf("the signature file of %s is not one ed25519 signature", name)
	default:
		u.Signature = sig
	}
	content, err := rs.get(ctx, u.URL+".content")
	if err != nil && !errors.Is(err, errNotPublished) {
		return published{}, err
	}
	r = published{update: u, content: strings.TrimSpace(string(content))}
	rs.mu.Lock()
	rs.known[key] = r
	rs.mu.Unlock()
	return r, nil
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

// runnerReleases is the releases a person's moor host add reads, nil when this portal publishes none.
func (rn *runners) runnerReleases() web.RunnerReleases {
	if rn.releases == nil {
		return nil
	}
	return rn.releases
}
