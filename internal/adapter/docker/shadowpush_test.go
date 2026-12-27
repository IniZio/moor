package docker

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/docker/dockertest"
)

// shadowPushTests are the shadow forge's tests of pushes to a blobless copy of a repository.
// shadowPushRuns is how often the proxy image runs each of shadowPushTests.
const shadowPushRuns = 10

var shadowPushTests = []string{
	"TestAThinPushAgainstAFileTheCopyLacksLands",
	"TestAPushOfManyFilesAgainstOldVersionsTheCopyLacksLandsThinOrNot",
	"TestAPushNeedingMoreOldFilesThanTheCopyFetchesIsRefusedWithWhy",
}

// The shadow forge takes a Try's push with the git the proxy image ships, not the one of the host or the CI runner:
// git 2.51 and later fail a push whose thin pack names a file the blobless copy lacks, unless the copy fetches it first.
// This runs the shadow forge's tests as a static binary in the proxy image, shadowPushRuns times each on half a CPU.
// receive-pack relays git's messages to the pusher 128 bytes a read, so a line splits across two packets only when
// a slow read finds it behind another one: half a CPU split a push of 6 files 1 run in 4, a free one 1 in 20.
func TestAPushToABloblessShadowLandsUnderTheProxyImagesGit(t *testing.T) {
	t.Parallel()
	cfg := adapter(t)
	dir, err := os.MkdirTemp("", "moor-shadowpush-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o755); err != nil { //nolint:gosec // the image's user reads the binary
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "shadowforge.test")
	build := exec.Command("go", "test", "-c", "-o", bin, "../shadowforge")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the shadow forge's tests: %v: %s", err, out)
	}
	t.Logf("proxy image git: %s", sh(t, "docker", "run", "--rm", "--name", cfg.Prefix+"-version", "--network", "none", "--entrypoint", "git", testImages.Proxy, "--version"))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	args := []string{
		"run", "--rm", "--name", cfg.Prefix + "-shadowpush", "--network", "none", "--read-only", "--tmpfs", "/tmp:exec,size=1g", "--cpus", "0.5",
		"-v", bin + ":/shadowforge.test:ro", "--entrypoint", "/shadowforge.test", testImages.Proxy,
		"-test.v", "-test.count", strconv.Itoa(shadowPushRuns), "-test.run", "^(" + strings.Join(shadowPushTests, "|") + ")$",
	}
	out, err := exec.CommandContext(ctx, "docker", dockertest.Owned(args)...).CombinedOutput()
	if err != nil {
		t.Fatalf("the shadow forge's push tests under the proxy image: %v:\n%s", err, out)
	}
	for _, name := range shadowPushTests {
		got := strings.Count(string(out), "--- PASS: "+name+" ")
		t.Logf("%s passed %d of %d runs under the proxy image", name, got, shadowPushRuns)
		if got != shadowPushRuns {
			t.Errorf("%s passed %d of %d runs under the proxy image:\n%s", name, got, shadowPushRuns, out)
		}
	}
}
