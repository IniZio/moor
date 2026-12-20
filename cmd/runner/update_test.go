package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// script is a stand-in runner binary that answers version with build, as a real build does.
func script(build string) string {
	return "#!/bin/sh\n[ \"$1\" = version ] && echo " + build + "\n"
}

// release is a fake release server holding one runner tarball.
type release struct {
	url, sha string
	tarball  []byte
}

func newRelease(t *testing.T, build string) release {
	t.Helper()
	return newReleaseOf(t, build, script(build))
}

// newReleaseOf is a release whose runner binary is body.
func newReleaseOf(t *testing.T, build, body string) release {
	t.Helper()
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	tw := tar.NewWriter(z)
	if err := tw.WriteHeader(&tar.Header{Name: binaryName, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(tw, body)
	_ = tw.Close()
	_ = z.Close()
	sum := sha256.Sum256(buf.Bytes())
	name := wire.RunnerAsset(build, runtime.GOOS, runtime.GOARCH)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v"+build+"/"+name {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(buf.Bytes())
	}))
	t.Cleanup(srv.Close)
	return release{url: srv.URL + "/v" + build + "/" + name, sha: hex.EncodeToString(sum[:]), tarball: buf.Bytes()}
}

func (r release) update(build string) wire.Update {
	return wire.Update{Build: build, URL: r.url, SHA256: r.sha}
}

// installedAt puts a stand-in binary of build in a fresh folder and gives the updater of it.
func installedAt(t *testing.T, build string) updater {
	t.Helper()
	exe := filepath.Join(t.TempDir(), binaryName)
	if err := os.WriteFile(exe, []byte(script(build)), 0o755); err != nil {
		t.Fatal(err)
	}
	return updater{exe: exe, build: build, supervised: true, http: http.DefaultClient, window: 2 * time.Second, log: slog.New(slog.DiscardHandler)}
}

// as is the updater of the same binary once it runs as build.
func (u updater) as(build string) updater {
	u.build = build
	return u
}

func buildOf(t *testing.T, exe string) string {
	t.Helper()
	out, err := exec.Command(exe, "version").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// files is what the binary's folder holds, by name.
func files(t *testing.T, u updater) []string {
	t.Helper()
	ents, err := os.ReadDir(filepath.Dir(u.exe))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out
}

// startUpdating runs a runner of up's build with self-update on, as serve does, against the rig's portal.
func (g *rig) startUpdating(up updater, bootWait time.Duration, h runner.Host) (*link.Session, <-chan error) {
	g.t.Helper()
	agent := g.portal.Agent()
	agent.Build = up.build
	cfg := runnerConfig(agent, h, sessions{connect: g.desks.connect, attach: g.ttys.attach, clear: g.clear, argv: []string{"harness"}}, "")
	cfg.BootWait = bootWait
	done := make(chan error, 1)
	go func() { done <- runUpdating(g.ctx, cfg, up) }()
	s, err := g.portal.Next(g.ctx)
	if err != nil {
		g.t.Fatal(err)
	}
	return s, done
}

func ended(t *testing.T, ctx context.Context, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		t.Fatal("the runner did not end")
		return nil
	}
}

func TestAGoodBuildTakesOverAndReadoptsTheRunningTask(t *testing.T) {
	g := newRig(t)
	up := installedAt(t, "1.0.0-nightly.1")
	rel := newRelease(t, "1.0.0-nightly.2")
	s, done := g.startUpdating(up, time.Second, g.host)
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil); err != nil {
		t.Fatal(err)
	}
	if err := call(g.ctx, s, wire.KindUpdate, rel.update("1.0.0-nightly.2"), nil); err != nil {
		t.Fatalf("a good update: %v", err)
	}
	if err := ended(t, g.ctx, done); !errors.Is(err, runner.ErrUpdated) {
		t.Fatalf("the old build ended with %v, want ErrUpdated", err)
	}
	if got := buildOf(t, up.exe); got != "1.0.0-nightly.2" {
		t.Fatalf("the binary in place is %s", got)
	}
	if got := buildOf(t, up.previous()); got != "1.0.0-nightly.1" {
		t.Fatalf("the previous binary kept is %s", got)
	}

	s, done = g.startUpdating(up.as("1.0.0-nightly.2"), time.Second, g.host)
	var st wire.RunnerStatusReply
	if err := call(g.ctx, s, wire.KindRunnerStatus, wire.RunnerStatus{}, &st); err != nil || st.Build != "1.0.0-nightly.2" {
		t.Fatalf("status of the new build %+v, %v", st, err)
	}
	await(t, g.ctx, watch(t, g.ctx, s), "the adopted session live", sessionIs("t1", "live"))
	if g.host.ups != 1 || len(g.desks.core("t1").Terminals()) != 1 {
		t.Fatalf("%d ups and %d sessions after the update, want the one launch kept", g.host.ups, len(g.desks.core("t1").Terminals()))
	}
	if _, err := os.Stat(up.pendingFile()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the trial is still pending after the new build linked: %v", err)
	}
	g.portal.Drop()
	_ = done
}

func TestABadChecksumIsRefusedAndTheOldBuildKeepsServing(t *testing.T) {
	g := newRig(t)
	up := installedAt(t, "1.0.0-nightly.1")
	rel := newRelease(t, "1.0.0-nightly.2")
	s, _ := g.startUpdating(up, time.Second, g.host)
	bad := rel.update("1.0.0-nightly.2")
	bad.SHA256 = strings.Repeat("0", 64)
	if err := call(g.ctx, s, wire.KindUpdate, bad, nil); !errors.Is(err, &wire.Error{Code: wire.CodeRefused}) || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("an update with a wrong checksum: %v", err)
	}
	if got := buildOf(t, up.exe); got != "1.0.0-nightly.1" {
		t.Fatalf("the binary in place is %s", got)
	}
	if got := files(t, up); len(got) != 1 {
		t.Fatalf("a refused update left %v beside the binary", got)
	}
	var st wire.RunnerStatusReply
	if err := call(g.ctx, s, wire.KindRunnerStatus, wire.RunnerStatus{}, &st); err != nil || st.Build != "1.0.0-nightly.1" {
		t.Fatalf("the old build after the refusal: %+v, %v", st, err)
	}
}

func TestABuildThatRejectsTheRunnersFlagsIsRefusedAndTheOldBuildStays(t *testing.T) {
	g := newRig(t)
	up := installedAt(t, "1.0.0-nightly.1")
	up.args = []string{"-portal", "wss://p/runner/link", "-id", "m1", "-key", "/k", "-harness", "claude"}
	rel := newReleaseOf(t, "1.0.0-nightly.2", "#!/bin/sh\n"+
		"for a; do [ \"$a\" = -harness ] && { echo 'runner err=\"flags: flag provided but not defined: -harness\"' >&2; exit 1; }; done\n"+
		"echo 1.0.0-nightly.2\n")
	s, _ := g.startUpdating(up, time.Second, g.host)
	err := call(g.ctx, s, wire.KindUpdate, rel.update("1.0.0-nightly.2"), nil)
	if !errors.Is(err, &wire.Error{Code: wire.CodeRefused}) || !strings.Contains(err.Error(), "not defined: -harness") {
		t.Fatalf("an update to a build that rejects -harness: %v", err)
	}
	if got := buildOf(t, up.exe); got != "1.0.0-nightly.1" || len(files(t, up)) != 1 {
		t.Fatalf("the binary in place is %s beside %v", got, files(t, up))
	}
}

func TestVersionChecksTheArgvAfterIt(t *testing.T) {
	serve := []string{"-portal", "wss://p/runner/link", "-id", "m1", "-key", "/k"}
	if err := run(append([]string{"version"}, serve...)); err != nil {
		t.Fatalf("version with a good argv: %v", err)
	}
	if err := run(append([]string{"version"}, append(serve, "-no-such-flag")...)); err == nil || !strings.Contains(err.Error(), "-no-such-flag") {
		t.Fatalf("version with an unknown flag: %v", err)
	}
	if err := run([]string{"version", "join", "-portal", "https://p", "-id", "m1", "-token", "t", "-key", "/k"}); err != nil {
		t.Fatalf("version with a join argv: %v", err)
	}
}

func TestWithAReleaseKeyBuiltInOnlyAWellSignedUpdateIsTaken(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	rel := newRelease(t, "1.0.0-nightly.2")
	name := wire.RunnerAsset("1.0.0-nightly.2", runtime.GOOS, runtime.GOARCH)
	line := wire.SumLine(rel.sha, name)
	for _, c := range []struct {
		what string
		sig  []byte
		ok   bool
	}{
		{"unsigned", nil, false},
		{"signed by another key", ed25519.Sign(other, line), false},
		{"signed over another line", ed25519.Sign(key, wire.SumLine(rel.sha, "moor-runner-x.tar.gz")), false},
		{"signed by the release key", ed25519.Sign(key, line), true},
	} {
		up := installedAt(t, "1.0.0-nightly.1")
		up.key = pub
		u := rel.update("1.0.0-nightly.2")
		u.Signature = c.sig
		staged, err := up.stage(context.Background(), u)
		if (err == nil) != c.ok {
			t.Fatalf("%s: %v", c.what, err)
		}
		if err == nil {
			staged.Discard()
		}
		if got := files(t, up); len(got) != 1 {
			t.Fatalf("%s: %v beside the binary", c.what, got)
		}
	}
}

func TestABuildThatNeverLinksIsRolledBackAndNotTriedAgain(t *testing.T) {
	g := newRig(t)
	up := installedAt(t, "1.0.0-nightly.1")
	up.window = 300 * time.Millisecond
	rel := newRelease(t, "1.0.0-nightly.2")
	staged, err := up.stage(g.ctx, rel.update("1.0.0-nightly.2"))
	if err != nil {
		t.Fatal(err)
	}
	if err := staged.Apply(); err != nil {
		t.Fatal(err)
	}

	agent := g.portal.Agent()
	agent.URL = "ws://127.0.0.1:1/runner/link"
	agent.Build = "1.0.0-nightly.2"
	cfg := runnerConfig(agent, g.host, sessions{connect: g.desks.connect}, "")
	if err := runUpdating(g.ctx, cfg, up.as("1.0.0-nightly.2")); !errors.Is(err, errRolledBack) {
		t.Fatalf("a build that cannot link ended with %v, want errRolledBack", err)
	}
	if got := buildOf(t, up.exe); got != "1.0.0-nightly.1" {
		t.Fatalf("after the rollback the binary in place is %s", got)
	}
	if _, err := os.Stat(up.pendingFile()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the trial is still pending after the rollback: %v", err)
	}

	s, _ := g.startUpdating(up, time.Second, g.host)
	err = call(g.ctx, s, wire.KindUpdate, rel.update("1.0.0-nightly.2"), nil)
	if !errors.Is(err, &wire.Error{Code: wire.CodeRefused}) || !strings.Contains(err.Error(), "rolled back") {
		t.Fatalf("the rolled back build named again: %v", err)
	}
	if got := buildOf(t, up.exe); got != "1.0.0-nightly.1" {
		t.Fatalf("the binary in place is %s", got)
	}
}

// gatedHost holds every boot until open is closed.
type gatedHost struct {
	*fakeHost
	open chan struct{}
}

func (h gatedHost) Up(ctx context.Context, b runner.Box) error {
	<-h.open
	return h.fakeHost.Up(ctx, b)
}

func TestAnUpdateWaitsForABootAndKeepsTheBuildWhileOneRunsOn(t *testing.T) {
	g := newRig(t)
	up := installedAt(t, "1.0.0-nightly.1")
	rel := newRelease(t, "1.0.0-nightly.2")
	h := gatedHost{fakeHost: g.host, open: make(chan struct{})}
	s, _ := g.startUpdating(up, 300*time.Millisecond, h)
	booted := make(chan error, 1)
	go func() { booted <- call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil) }()
	time.Sleep(100 * time.Millisecond)
	if err := call(g.ctx, s, wire.KindUpdate, rel.update("1.0.0-nightly.2"), nil); !errors.Is(err, &wire.Error{Code: wire.CodeBusy}) {
		t.Fatalf("an update during a boot: %v", err)
	}
	close(h.open)
	if err := <-booted; err != nil {
		t.Fatalf("the boot the update waited on: %v", err)
	}
	if got := buildOf(t, up.exe); got != "1.0.0-nightly.1" || len(files(t, up)) != 1 {
		t.Fatalf("the binary in place is %s beside %v", got, files(t, up))
	}
}

func (h gatedHost) BuildWarm(ctx context.Context, b runner.WarmBuild) (runner.WarmBuilt, error) {
	<-h.open
	return h.fakeHost.BuildWarm(ctx, b)
}

func TestAnUpdateWaitsForAWarmBuildAndKeepsTheBuildWhileOneRunsOn(t *testing.T) {
	g := newRig(t)
	up := installedAt(t, "1.0.0-nightly.1")
	rel := newRelease(t, "1.0.0-nightly.2")
	h := gatedHost{fakeHost: g.host, open: make(chan struct{})}
	s, _ := g.startUpdating(up, 300*time.Millisecond, h)
	built := make(chan error, 1)
	go func() { built <- call(g.ctx, s, wire.KindWarmBuild, warmBuildMsg(), nil) }()
	time.Sleep(100 * time.Millisecond)
	err := call(g.ctx, s, wire.KindUpdate, rel.update("1.0.0-nightly.2"), nil)
	if !errors.Is(err, &wire.Error{Code: wire.CodeBusy}) || !strings.Contains(err.Error(), "warm build") {
		t.Fatalf("an update during a warm build: %v", err)
	}
	close(h.open)
	if err := <-built; err != nil {
		t.Fatalf("the warm build the update waited on: %v", err)
	}
	if got := buildOf(t, up.exe); got != "1.0.0-nightly.1" || len(files(t, up)) != 1 {
		t.Fatalf("the binary in place is %s beside %v", got, files(t, up))
	}
}

func TestARunnerOutsideAServiceManagerDoesNotUpdateItself(t *testing.T) {
	up := installedAt(t, "1.0.0-nightly.1")
	up.supervised = false
	rel := newRelease(t, "1.0.0-nightly.2")
	if _, err := up.stage(context.Background(), rel.update("1.0.0-nightly.2")); err == nil || !strings.Contains(err.Error(), "service manager") {
		t.Fatalf("an update outside a service manager: %v", err)
	}
}

func TestTheBuiltInReleaseKeyReads(t *testing.T) {
	if _, err := releaseKey(); err != nil {
		t.Fatal(err)
	}
}

// A deploy whose portal names a new build in the welcome has the runner take it before it serves the link, so the link
// drops once and not again when the runner restarts into the new build.
func TestABuildNamedInTheWelcomeIsTakenBeforeTheLinkServes(t *testing.T) {
	g := newRig(t)
	up := installedAt(t, "1.0.0-nightly.1")
	rel := newRelease(t, "1.0.0-nightly.2")
	g.portal.Offer(rel.update("1.0.0-nightly.2"))
	s, done := g.startUpdating(up, time.Second, g.host)
	if err := ended(t, g.ctx, done); !errors.Is(err, runner.ErrUpdated) {
		t.Fatalf("the old build ended with %v, want ErrUpdated", err)
	}
	if err := call(g.ctx, s, wire.KindRunnerStatus, wire.RunnerStatus{}, nil); err == nil {
		t.Fatal("the old build served the link it was told to update on")
	}
	if got := buildOf(t, up.exe); got != "1.0.0-nightly.2" {
		t.Fatalf("the binary in place is %s", got)
	}

	s, _ = g.startUpdating(up.as("1.0.0-nightly.2"), time.Second, g.host)
	var st wire.RunnerStatusReply
	if err := call(g.ctx, s, wire.KindRunnerStatus, wire.RunnerStatus{}, &st); err != nil || st.Build != "1.0.0-nightly.2" {
		t.Fatalf("status of the new build %+v, %v", st, err)
	}
	g.portal.Drop()
}

func TestABuildNamedInTheWelcomeThatCannotBeTakenLeavesTheLinkServing(t *testing.T) {
	g := newRig(t)
	up := installedAt(t, "1.0.0-nightly.1")
	up.supervised = false
	rel := newRelease(t, "1.0.0-nightly.2")
	g.portal.Offer(rel.update("1.0.0-nightly.2"))
	s, _ := g.startUpdating(up, time.Second, g.host)
	var st wire.RunnerStatusReply
	if err := call(g.ctx, s, wire.KindRunnerStatus, wire.RunnerStatus{}, &st); err != nil || st.Build != "1.0.0-nightly.1" {
		t.Fatalf("status of the build that could not update %+v, %v", st, err)
	}
	if err := call(g.ctx, s, wire.KindUpdate, rel.update("1.0.0-nightly.2"), nil); err == nil || !strings.Contains(err.Error(), "service manager") {
		t.Fatalf("the offer over the link must still say why: %v", err)
	}
	g.portal.Drop()
}

// A boot in flight when the welcome names a new build leaves the update to the offer over the link, which waits for the
// boot. The relink itself never waits for it.
func TestABuildNamedInTheWelcomeDuringABootDoesNotHoldTheLink(t *testing.T) {
	g := newRig(t)
	up := installedAt(t, "1.0.0-nightly.1")
	rel := newRelease(t, "1.0.0-nightly.2")
	h := gatedHost{fakeHost: g.host, open: make(chan struct{})}
	const bootWait = 10 * time.Second
	s, _ := g.startUpdating(up, bootWait, h)
	go func() { _ = call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil) }()
	time.Sleep(100 * time.Millisecond)

	g.portal.Offer(rel.update("1.0.0-nightly.2"))
	g.portal.Drop()
	s, err := g.portal.Next(g.ctx)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	var st wire.RunnerStatusReply
	if err := call(g.ctx, s, wire.KindRunnerStatus, wire.RunnerStatus{}, &st); err != nil || st.Build != "1.0.0-nightly.1" {
		t.Fatalf("status after the relink %+v, %v", st, err)
	}
	if waited := time.Since(start); waited > bootWait/2 {
		t.Fatalf("the relink waited %s for the boot", waited)
	}
	close(h.open)
	if got := buildOf(t, up.exe); got != "1.0.0-nightly.1" || len(files(t, up)) != 1 {
		t.Fatalf("the binary in place is %s beside %v", got, files(t, up))
	}
	g.portal.Drop()
}

// The runner that takes an update keeps the link until the portal has its answer and closes the stream: a link that
// ended first could fail the portal's call, which then counts the update refused, though the runner took it.
func TestAnUpdatedRunnerRestartsOnlyOnceThePortalClosedTheAnsweredStream(t *testing.T) {
	g := newRig(t)
	up := installedAt(t, "1.0.0-nightly.1")
	rel := newRelease(t, "1.0.0-nightly.2")
	s, done := g.startUpdating(up, time.Second, g.host)
	st, err := s.Open(g.ctx, wire.KindUpdate, rel.update("1.0.0-nightly.2"), nil)
	if err != nil {
		t.Fatalf("a good update: %v", err)
	}
	select {
	case err := <-done:
		t.Fatalf("the runner ended with %v while the portal still held the answered stream", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := st.Close(); err != nil {
		t.Fatalf("closing the answered stream: %v", err)
	}
	if err := ended(t, g.ctx, done); !errors.Is(err, runner.ErrUpdated) {
		t.Fatalf("the old build ended with %v, want ErrUpdated", err)
	}
}
