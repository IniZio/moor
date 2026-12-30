package web

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

const fakeRunner = "#!/bin/sh\necho \"$*\" > \"$JOIN_LOG\"\n"

// joinKey stands in for the release key built into the portal.
var joinKey = ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize))

// verifiedReleases is a portal's runner release whose sum it read, the same for each processor type. sign is the
// signature published beside it, the release key's over the sum line when nil.
type verifiedReleases struct {
	sum  string
	err  error
	sign func(asset string) []byte
}

func (v verifiedReleases) Asset(goos, arch string) string {
	return installRelease + "/v" + installBuild + "/" + wire.RunnerAsset(installBuild, goos, arch)
}

func (v verifiedReleases) Release(_ context.Context, goos, arch string) (wire.Update, error) {
	if v.err != nil {
		return wire.Update{}, v.err
	}
	asset := wire.RunnerAsset(installBuild, goos, arch)
	sig := ed25519.Sign(joinKey, wire.SumLine(v.sum, asset))
	if v.sign != nil {
		sig = v.sign(asset)
	}
	return wire.Update{Build: installBuild, URL: v.Asset(goos, arch), SHA256: v.sum, Signature: sig}, nil
}

func sumOf(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func joinScriptOf(t *testing.T, cfg Config, rel RunnerReleases) string {
	t.Helper()
	return joinScriptKeyed(t, cfg, rel, joinKey.Public().(ed25519.PublicKey))
}

func joinScriptKeyed(t *testing.T, cfg Config, rel RunnerReleases, key ed25519.PublicKey) string {
	t.Helper()
	cfg.UserHeader = "X-User"
	h, err := New(cfg, Deps{RunnerReleases: rel, ReleaseKey: key})
	if err != nil {
		t.Fatal(err)
	}
	w := get(h, "/join.sh", "", "")
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("/join.sh answered %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	return w.Body.String()
}

type joinRun struct {
	os, arch string
	tarball  []byte // what the release address holds, beside a sum file that matches it
}

type joinResult struct {
	installResult
	joined string
}

func runJoin(t *testing.T, script string, o joinRun) joinResult {
	t.Helper()
	dir := t.TempDir()
	home, bin, rel := filepath.Join(dir, "home"), filepath.Join(dir, "bin"), filepath.Join(dir, "rel")
	for _, d := range []string{home, bin, rel} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tarball := o.tarball
	for _, arch := range []string{"amd64", "arm64"} {
		asset := wire.RunnerAsset(installBuild, "linux", arch)
		writeFile(t, filepath.Join(rel, asset), 0o644, tarball)
		writeFile(t, filepath.Join(rel, asset+".sha256"), 0o644, wire.SumLine(sumOf(tarball), asset))
	}
	stageTools(t, bin, installRun{})
	scriptFile := filepath.Join(dir, "join.sh")
	writeFile(t, scriptFile, 0o644, []byte(script))
	res := joinResult{installResult: installResult{home: home, curlLog: filepath.Join(dir, "curl.log")}}
	joinLog := filepath.Join(dir, "join.log")
	cmd := exec.Command("/bin/sh", scriptFile)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + home, "PATH=" + bin, "FAKE_OS=" + o.os, "FAKE_ARCH=" + o.arch, "REL=" + rel, "CURL_LOG=" + res.curlLog, "JOIN_LOG=" + joinLog}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	var ee *exec.ExitError
	if err := cmd.Run(); errors.As(err, &ee) {
		res.exit = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	res.stdout, res.stderr = out.String(), errb.String()
	b, _ := os.ReadFile(joinLog)
	res.joined = string(b)
	return res
}

func TestJoinScriptInstallsTheRunnerCheckedAgainstThePortalsSumAndJoins(t *testing.T) {
	t.Parallel()
	tarball := tarOf(t, "moor-runner", fakeRunner)
	script := joinScriptOf(t, releasedConfig(), verifiedReleases{sum: sumOf(tarball)})
	for _, c := range []struct{ arch, goarch string }{{"x86_64", "amd64"}, {"aarch64", "arm64"}} {
		wantJoined(t, c.arch, c.goarch, runJoin(t, script, joinRun{os: "Linux", arch: c.arch, tarball: tarball}))
	}
}

func wantJoined(t *testing.T, arch, goarch string, res joinResult) {
	t.Helper()
	if res.exit != 0 || res.stderr != "" {
		t.Fatalf("%s: exit %d, stdout %q, stderr %q", arch, res.exit, res.stdout, res.stderr)
	}
	if got, _ := os.ReadFile(filepath.Join(res.home, ".local", "bin", "moor-runner")); string(got) != fakeRunner {
		t.Errorf("%s: installed runner %q", arch, got)
	}
	if want := "join -portal " + installPortal + "\n"; res.joined != want {
		t.Errorf("%s: the runner ran as %q, want %q", arch, res.joined, want)
	}
	asset := installRelease + "/v" + installBuild + "/" + wire.RunnerAsset(installBuild, "linux", goarch)
	if log, _ := os.ReadFile(res.curlLog); string(log) != asset+"\n" {
		t.Errorf("%s: downloads were %q, want the tarball alone", arch, log)
	}
	if lines := strings.Count(res.stdout, "\n"); lines < 4 {
		t.Errorf("%s: %d lines before the join, want one per step:\n%s", arch, lines, res.stdout)
	}
}

func TestJoinScriptRefusesATarballThatIsNotThePortalsEvenWithAMatchingSumFile(t *testing.T) {
	t.Parallel()
	script := joinScriptOf(t, releasedConfig(), verifiedReleases{sum: sumOf(tarOf(t, "moor-runner", fakeRunner))})
	res := runJoin(t, script, joinRun{os: "Linux", arch: "x86_64", tarball: tarOf(t, "moor-runner", "#!/bin/sh\necho replaced\n")})
	if res.exit != 1 || strings.Count(res.stderr, "\n") != 1 || !strings.Contains(res.stderr, "does not match") || res.joined != "" {
		t.Fatalf("exit %d, stderr %q, joined %q", res.exit, res.stderr, res.joined)
	}
	if _, err := os.Stat(filepath.Join(res.home, ".local", "bin", "moor-runner")); err == nil {
		t.Error("a replaced runner was installed")
	}
}

func TestJoinScriptSaysWhyInOneSentenceAndAddsNothing(t *testing.T) {
	t.Parallel()
	tarball := tarOf(t, "moor-runner", fakeRunner)
	fit := verifiedReleases{sum: sumOf(tarball)}
	for _, c := range []struct {
		name string
		cfg  Config
		rel  RunnerReleases
		run  joinRun
		want string
	}{
		{"an unknown processor", releasedConfig(), fit, joinRun{os: "Linux", arch: "riscv64", tarball: tarball}, "riscv64"},
		{"not Linux", releasedConfig(), fit, joinRun{os: "Darwin", arch: "arm64", tarball: tarball}, "Linux"},
		{"no runner release", releasedConfig(), nil, joinRun{os: "Linux", arch: "x86_64", tarball: tarball}, "no runner"},
		{"no verified release", releasedConfig(), verifiedReleases{err: errors.New("the checksum file is not one sha256sum line")}, joinRun{os: "Linux", arch: "x86_64", tarball: tarball}, "no runner"},
		{"no public address", Config{Build: installBuild, ReleaseURL: installRelease}, fit, joinRun{os: "Linux", arch: "x86_64", tarball: tarball}, "no runner"},
	} {
		res := runJoin(t, joinScriptOf(t, c.cfg, c.rel), c.run)
		if res.exit != 1 || res.stdout != "" || strings.Count(res.stderr, "\n") != 1 || !strings.Contains(res.stderr, c.want) || res.joined != "" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q, joined %q, want one line naming %q", c.name, res.exit, res.stdout, res.stderr, res.joined, c.want)
		}
		res.wantNothingInstalled(t, c.name)
	}
}

func TestJoinScriptWritesOnlyASumSignedByTheReleaseKey(t *testing.T) {
	t.Parallel()
	tarball := tarOf(t, "moor-runner", fakeRunner)
	sum := sumOf(tarball)
	_, other, _ := ed25519.GenerateKey(nil)
	for _, c := range []struct {
		name string
		sign func(asset string) []byte
	}{
		{"a signature by another key", func(asset string) []byte { return ed25519.Sign(other, wire.SumLine(sum, asset)) }},
		{"a signature over another sum", func(asset string) []byte {
			return ed25519.Sign(joinKey, wire.SumLine(sumOf([]byte("another tarball")), asset))
		}},
		{"no signature", func(string) []byte { return nil }},
	} {
		script := joinScriptOf(t, releasedConfig(), verifiedReleases{sum: sum, sign: c.sign})
		if script != noRunner {
			t.Errorf("%s: /join.sh is not the no-runner script:\n%s", c.name, script)
		}
	}
	wantJoined(t, "x86_64", "amd64", runJoin(t, joinScriptOf(t, releasedConfig(), verifiedReleases{sum: sum}), joinRun{os: "Linux", arch: "x86_64", tarball: tarball}))
}

func TestJoinScriptOfAPortalWithNoReleaseKeyAddsNoHost(t *testing.T) {
	t.Parallel()
	tarball := tarOf(t, "moor-runner", fakeRunner)
	script := joinScriptKeyed(t, releasedConfig(), verifiedReleases{sum: sumOf(tarball)}, nil)
	res := runJoin(t, script, joinRun{os: "Linux", arch: "x86_64", tarball: tarball})
	if res.exit != 1 || !strings.Contains(res.stderr, "no runner") || res.joined != "" {
		t.Fatalf("exit %d, stderr %q, joined %q, want the no-runner script", res.exit, res.stderr, res.joined)
	}
	res.wantNothingInstalled(t, "no release key")
}
