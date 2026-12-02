package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// releaseKeyText is the release key's public half, base64. Empty checks an update by the sha256 alone.
//
//go:embed release-key.pub
var releaseKeyText string

func releaseKey() (ed25519.PublicKey, error) {
	s := strings.TrimSpace(releaseKeyText)
	if s == "" {
		return nil, nil
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("the built-in release key is not a base64 ed25519 public key")
	}
	return b, nil
}

// errRolledBack ends a new build that did not link in time, once the previous one is back in place.
var errRolledBack = errors.New("this build did not link in time and the previous build is back in place")

const (
	linkWindow = 2 * time.Minute
	maxTarball = 512 << 20
	binaryName = "moor-runner"
)

// updater swaps the binary at exe for a release build. Beside exe it keeps the previous binary, a pending file while
// a new build is on trial, and a marker naming a rolled back build, so that build is not tried again.
type updater struct {
	exe, build string
	args       []string
	key        ed25519.PublicKey
	supervised bool
	http       *http.Client
	window     time.Duration
	log        *slog.Logger
}

type pending struct {
	From     string    `json:"from"`
	To       string    `json:"to"`
	Deadline time.Time `json:"deadline"`
}

type marker struct {
	Build  string `json:"build"`
	Reason string `json:"reason"`
}

func (u updater) previous() string    { return u.exe + ".previous" }
func (u updater) pendingFile() string { return u.exe + ".pending" }
func (u updater) markerFile() string  { return u.exe + ".rolled-back" }

// hostUpdater updates this very binary. systemd sets INVOCATION_ID in each service it starts.
func hostUpdater(build string) (updater, error) {
	exe, err := executable()
	if err != nil {
		return updater{}, err
	}
	key, err := releaseKey()
	if err != nil {
		return updater{}, err
	}
	return updater{
		exe: exe, build: build, args: os.Args[1:], key: key, supervised: os.Getenv("INVOCATION_ID") != "",
		http: &http.Client{Timeout: 10 * time.Minute}, window: linkWindow, log: slog.Default(),
	}, nil
}

// runUpdating runs the runner. A build on trial that does not link within its window ends with errRolledBack.
func runUpdating(ctx context.Context, cfg runner.Config, up updater) error {
	cfg.Update = up.stage
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	if t := up.begin(); t != nil {
		cfg.Linked = t.linked
		timer := time.AfterFunc(time.Until(t.p.Deadline), func() {
			if t.expire() {
				cancel(errRolledBack)
			}
		})
		defer timer.Stop()
	}
	err := runner.New(cfg).Run(ctx)
	if errors.Is(context.Cause(ctx), errRolledBack) {
		return errRolledBack
	}
	return err //nolint:wrapcheck // serve branches on the runner's own errors
}

// stage fetches and checks the build beside the binary. Nothing is swapped until Apply.
func (u updater) stage(ctx context.Context, w wire.Update) (runner.Staged, error) {
	if err := u.admit(w); err != nil {
		return runner.Staged{}, err
	}
	bin, err := u.fetch(ctx, w)
	if err != nil {
		return runner.Staged{}, err
	}
	if err := probe(ctx, bin, w.Build, u.args); err != nil {
		_ = os.Remove(bin)
		return runner.Staged{}, err
	}
	return runner.Staged{Apply: func() error { return u.swap(bin, w.Build) }, Discard: func() { _ = os.Remove(bin) }}, nil
}

func (u updater) admit(w wire.Update) error {
	if !u.supervised {
		return errors.New("this runner runs outside a service manager, so nothing would start a new build: update it by hand")
	}
	if m, ok := u.rolledBack(); ok && m.Build == w.Build {
		return fmt.Errorf("build %s was rolled back on this machine (%s); remove %s to let it try again", w.Build, m.Reason, u.markerFile())
	}
	name := wire.RunnerAsset(w.Build, runtime.GOOS, runtime.GOARCH)
	if p, err := url.Parse(w.URL); err != nil || path.Base(p.Path) != name {
		return fmt.Errorf("%s is not the tarball %s", w.URL, name)
	}
	if u.key != nil && !ed25519.Verify(u.key, wire.SumLine(w.SHA256, name), w.Signature) {
		return fmt.Errorf("the checksum of build %s is not signed by the release key built into this runner", w.Build)
	}
	return nil
}

func (u updater) fetch(ctx context.Context, w wire.Update) (string, error) {
	tgz, err := u.download(ctx, w.URL)
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(tgz) }()
	sum, err := sha256Of(tgz)
	if err != nil {
		return "", err
	}
	if sum != w.SHA256 {
		return "", fmt.Errorf("the tarball of build %s has sha256 %s, not %s", w.Build, sum, w.SHA256)
	}
	return u.unpack(tgz)
}

func (u updater) download(ctx context.Context, from string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, from, nil)
	if err != nil {
		return "", fmt.Errorf("download: %w", err)
	}
	resp, err := u.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("download: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s: %s", from, resp.Status)
	}
	return u.temp(".tar.gz", io.LimitReader(resp.Body, maxTarball), 0o600)
}

// temp writes r to a new file beside the binary, so a rename swaps it in on the same file system.
func (u updater) temp(suffix string, r io.Reader, mode os.FileMode) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(u.exe), "."+binaryName+"-*"+suffix)
	if err != nil {
		return "", fmt.Errorf("a file beside the binary: %w", err)
	}
	_, err = io.Copy(f, r)
	err = errors.Join(err, f.Chmod(mode), f.Close())
	if err != nil {
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("write %s: %w", f.Name(), err)
	}
	return f.Name(), nil
}

func sha256Of(p string) (string, error) {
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

func (u updater) unpack(tgz string) (string, error) {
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
			return "", fmt.Errorf("unpack: no %s in the tarball: %w", binaryName, err)
		}
		if h.Name == binaryName && h.Typeflag == tar.TypeReg {
			return u.temp("", io.LimitReader(tr, maxTarball), 0o755)
		}
	}
}

// probe runs the new binary once with this runner's argv, so a build for another platform, a broken one, or one
// that would not start from the service's argv is never swapped in.
func probe(ctx context.Context, bin, build string, args []string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, append([]string{"version"}, args...)...).Output()
	if ee := (*exec.ExitError)(nil); errors.As(err, &ee) && len(ee.Stderr) > 0 {
		lines := strings.Split(strings.TrimSpace(string(ee.Stderr)), "\n")
		return fmt.Errorf("the new binary refuses this runner's arguments: %s", lines[len(lines)-1])
	}
	if err != nil {
		return fmt.Errorf("the new binary does not run here: %w", err)
	}
	if got := strings.TrimSpace(string(out)); got != build {
		return fmt.Errorf("the new binary says it is build %q, not %s", got, build)
	}
	return nil
}

func (u updater) swap(bin, to string) error {
	p, err := json.Marshal(pending{From: u.build, To: to, Deadline: time.Now().Add(u.window)})
	if err != nil {
		return fmt.Errorf("swap: %w", err)
	}
	if err := u.writeFile(u.pendingFile(), p); err != nil {
		return err
	}
	_ = os.Remove(u.previous())
	if err := os.Link(u.exe, u.previous()); err != nil {
		return fmt.Errorf("keep the previous binary: %w", err)
	}
	if err := os.Rename(bin, u.exe); err != nil {
		return fmt.Errorf("swap in build %s: %w", to, err)
	}
	return nil
}

func (u updater) writeFile(p string, data []byte) error {
	tmp, err := u.temp(".json", strings.NewReader(string(data)), 0o600)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("write %s: %w", p, err)
	}
	return nil
}

func readJSON(p string, v any) bool {
	b, err := os.ReadFile(p)
	return err == nil && json.Unmarshal(b, v) == nil
}

func (u updater) rolledBack() (marker, bool) {
	var m marker
	return m, readJSON(u.markerFile(), &m)
}

// begin starts the trial of this build when a pending update swapped it in. Any other pending file is stale.
func (u updater) begin() *trial {
	var p pending
	if !readJSON(u.pendingFile(), &p) {
		return nil
	}
	if p.To != u.build {
		_ = os.Remove(u.pendingFile())
		return nil
	}
	return &trial{u: u, p: p}
}

// trial is a new build's first run. The first of linked and expire decides it.
type trial struct {
	u    updater
	p    pending
	once sync.Once
}

func (t *trial) linked() {
	t.once.Do(func() {
		_ = os.Remove(t.u.pendingFile())
		_ = os.Remove(t.u.markerFile())
		t.u.log.Info("update linked", "build", t.p.To, "from", t.p.From)
	})
}

func (t *trial) expire() bool {
	did := false
	t.once.Do(func() {
		did = true
		m, _ := json.Marshal(marker{Build: t.p.To, Reason: fmt.Sprintf("it did not link within %s", t.u.window)})
		err := errors.Join(os.Rename(t.u.previous(), t.u.exe), t.u.writeFile(t.u.markerFile(), m), os.Remove(t.u.pendingFile()))
		t.u.log.Warn("update rolled back", "build", t.p.To, "to", t.p.From, "err", err)
	})
	return did
}
