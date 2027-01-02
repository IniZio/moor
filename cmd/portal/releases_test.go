package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/machine"
	"github.com/IniZio/moor/internal/wire"
)

const sum = "4f2a000000000000000000000000000000000000000000000000000000000000"

// releaseFiles is a fake release host: path to body, with a count of reads.
type releaseFiles struct {
	mu    sync.Mutex
	files map[string][]byte
	reads int
}

func (f *releaseFiles) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	b, ok := f.files[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write(b)
}

func (f *releaseFiles) put(path string, b []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[path] = b
}

func releaseHost(t *testing.T) (*releaseFiles, *releases) {
	t.Helper()
	f := &releaseFiles{files: map[string][]byte{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, newReleases(srv.URL+"/download", "1.0.0-nightly.9", srv.Client())
}

const asset = "/download/v1.0.0-nightly.9/moor-runner-1.0.0-nightly.9-linux-arm64.tar.gz"

var arm = machine.Peer{ID: "m1", Build: "1.0.0-nightly.8", OS: "linux", Arch: "arm64"}

func TestARunnerOfAnotherBuildIsNamedThePortalsReleaseWithItsPublishedChecksumAndSignature(t *testing.T) {
	t.Parallel()
	f, rs := releaseHost(t)
	f.put(asset+".sha256", wire.SumLine(sum, "moor-runner-1.0.0-nightly.9-linux-arm64.tar.gz"))
	sig := bytes.Repeat([]byte{7}, 64)
	f.put(asset+".sha256.sig", sig)
	u, note, ok := rs.Update(context.Background(), arm)
	if !ok || note != "" || u.Build != "1.0.0-nightly.9" || !strings.HasSuffix(u.URL, asset) || u.SHA256 != sum || !bytes.Equal(u.Signature, sig) {
		t.Fatalf("update %+v, %q, %v", u, note, ok)
	}
	reads := f.reads
	if again, _, _ := rs.Update(context.Background(), arm); again.SHA256 != sum || f.reads != reads {
		t.Fatalf("the second runner on the platform read the release again: %d reads, then %d", reads, f.reads)
	}
}

func TestAReleaseWithoutASignatureIsNamedWithTheChecksumAlone(t *testing.T) {
	t.Parallel()
	f, rs := releaseHost(t)
	f.put(asset+".sha256", wire.SumLine(sum, "moor-runner-1.0.0-nightly.9-linux-arm64.tar.gz"))
	if u, _, ok := rs.Update(context.Background(), arm); !ok || u.SHA256 != sum || u.Signature != nil {
		t.Fatalf("update %+v, %v", u, ok)
	}
}

func TestAChecksumThatCannotBeReadSendsNoUpdateAndSaysWhy(t *testing.T) {
	t.Parallel()
	f, rs := releaseHost(t)
	if _, note, ok := rs.Update(context.Background(), arm); ok || !strings.Contains(note, "Not updated to 1.0.0-nightly.9") || !strings.Contains(note, "not published") {
		t.Fatalf("a release with no checksum: %q, %v", note, ok)
	}
	f.put(asset+".sha256", []byte(sum+"  another-file.tar.gz\n"))
	if _, note, ok := rs.Update(context.Background(), arm); ok || !strings.Contains(note, "not one sha256sum line") {
		t.Fatalf("a checksum of another file: %q, %v", note, ok)
	}
	f.put(asset+".sha256", wire.SumLine(sum, "moor-runner-1.0.0-nightly.9-linux-arm64.tar.gz"))
	f.put(asset+".sha256.sig", []byte("short"))
	if _, note, ok := rs.Update(context.Background(), arm); ok || !strings.Contains(note, "signature") {
		t.Fatalf("a bad signature file: %q, %v", note, ok)
	}
	f.put(asset+".sha256.sig", bytes.Repeat([]byte{7}, 64))
	if _, _, ok := rs.Update(context.Background(), arm); !ok {
		t.Fatal("a failure was kept: the release published since is not named")
	}
}

// The offer goes through offerOf, as the welcome of a real link makes it.
func TestAReleaseUpdatesARunnerOnlyWhenTheRunnerItselfChanged(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, runner, release string
		updates               bool
	}{
		{"a release that changed only the portal", "c1", "c1\n", false},
		{"a release that changed the runner", "c1", "c2\n", true},
		{"an older runner, which tells no content", "", "c1\n", true},
		{"a release that publishes no content", "c1", "", true},
		{"neither tells a content", "", "", true},
	} {
		f, rs := releaseHost(t)
		f.put(asset+".sha256", wire.SumLine(sum, "moor-runner-1.0.0-nightly.9-linux-arm64.tar.gz"))
		if c.release != "" {
			f.put(asset+".content", []byte(c.release))
		}
		a := link.Accepted{Runner: "m1", Build: "1.0.0-nightly.8", OS: "linux", Arch: "arm64", Content: c.runner}
		if u, ok := offerOf(rs)(context.Background(), a); ok != c.updates || (ok && u.SHA256 != sum) {
			t.Errorf("%s: offered %+v, %v, want an update %v", c.name, u, ok, c.updates)
		}
		if _, note, ok := rs.Update(context.Background(), peerOf(a)); ok != c.updates || note != "" {
			t.Errorf("%s: over the link %q, %v, want an update %v and no note", c.name, note, ok, c.updates)
		}
	}
}

func TestTheSameBuildGetsNothingAndAnOldBuildIsToldToUpdateByHand(t *testing.T) {
	t.Parallel()
	_, rs := releaseHost(t)
	same := arm
	same.Build = "1.0.0-nightly.9"
	if _, note, ok := rs.Update(context.Background(), same); ok || note != "" {
		t.Fatalf("the portal's own build: %q, %v", note, ok)
	}
	old := machine.Peer{ID: "m1", Build: "1.0.0-nightly.3"}
	if _, note, ok := rs.Update(context.Background(), old); ok || !strings.Contains(note, "by hand") {
		t.Fatalf("a build that sends no platform: %q, %v", note, ok)
	}
}

func TestAKubeRunnerIsNotOfferedAnUpdateNorToldToUpdateByHand(t *testing.T) {
	t.Parallel()
	_, rs := releaseHost(t)
	k := arm
	k.Provider = domain.ProviderKube
	if _, note, ok := rs.Update(context.Background(), k); ok || note != "" {
		t.Fatalf("a kube runner of another build: %q, %v", note, ok)
	}
	k.OS, k.Arch = "", ""
	if _, note, ok := rs.Update(context.Background(), k); ok || note != "" {
		t.Fatalf("a kube runner that sends no platform: %q, %v", note, ok)
	}
}

func TestOnlyAReleaseTheReleaseKeySignedIsSigned(t *testing.T) {
	t.Parallel()
	pub, key, _ := ed25519.GenerateKey(nil)
	_, other, _ := ed25519.GenerateKey(nil)
	name := "moor-runner-1.0.0-nightly.9-linux-arm64.tar.gz"
	for _, c := range []struct {
		name string
		sig  []byte
		key  ed25519.PublicKey
		ok   bool
	}{
		{"signed by the release key", ed25519.Sign(key, wire.SumLine(sum, name)), pub, true},
		{"signed by another key", ed25519.Sign(other, wire.SumLine(sum, name)), pub, false},
		{"a signature over another sum", ed25519.Sign(key, wire.SumLine(strings.Repeat("9", 64), name)), pub, false},
		{"no signature", nil, pub, false},
		{"no release key built in", ed25519.Sign(key, wire.SumLine(sum, name)), nil, false},
	} {
		f, rs := releaseHost(t)
		rs.key = func() (ed25519.PublicKey, error) { return c.key, nil }
		f.put(asset+".sha256", wire.SumLine(sum, name))
		if c.sig != nil {
			f.put(asset+".sha256.sig", c.sig)
		}
		u, err := rs.Signed(context.Background(), "linux", "arm64")
		if got := err == nil; got != c.ok || (c.ok && u.SHA256 != sum) {
			t.Errorf("%s: %+v, %v, want signed %v", c.name, u, err, c.ok)
		}
	}
}
