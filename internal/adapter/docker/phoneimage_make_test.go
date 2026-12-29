package docker

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// makeRule gives a Makefile variable's line or a target's recipe, read as text: running make would run the suite.
func makeRule(t *testing.T, start string) string {
	t.Helper()
	text, err := os.ReadFile("../../../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(text), "\n"+start)
	if !ok {
		t.Fatalf("the Makefile has no %q", start)
	}
	rule, _, _ := strings.Cut(rest, "\n\n")
	return rule
}

// The phone image is 4.6 GB, so the images every Docker test shard builds leave it to TestBoxPhone.
func TestTheImagesEveryDockerShardBuildsLeaveOutThePhone(t *testing.T) {
	if line, _, _ := strings.Cut(makeRule(t, "IMAGES :="), "\n"); strings.Contains(line, "phone") {
		t.Errorf("make images builds the phone image for every Docker test shard: IMAGES%s", line)
	}
}

func TestTheReleasePushesThePhoneImageUnderItsVersion(t *testing.T) {
	if line, _, _ := strings.Cut(makeRule(t, "RELEASE_IMAGES :="), "\n"); !strings.Contains(line, "phone") {
		t.Errorf("RELEASE_IMAGES%s does not name the phone image", line)
	}
	recipe := makeRule(t, "release-images:")
	for _, want := range []string{"for i in $(RELEASE_IMAGES);", "phone:$(PHONE_VERSION)"} {
		if !strings.Contains(recipe, want) {
			t.Errorf("make release-images does not contain %q:\n%s", want, recipe)
		}
	}
}

func TestTestDockerRemovesThePhoneImageTestBoxPhoneBuilds(t *testing.T) {
	if recipe := makeRule(t, "test-docker-held:"); !strings.Contains(recipe, "$(RELEASE_IMAGES:%=$(IMAGE_PREFIX)%:$(IMAGE_TAG))") {
		t.Errorf("make test-docker does not remove the phone image after the run:\n%s", recipe)
	}
}

// A go on PATH that only fails proves test-shard.sh --holds answers by the name alone, listing no package.
func TestOneShardOfEachCountHoldsTestBoxPhone(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte("#!/bin/sh\necho test-shard.sh ran go >&2; exit 97\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= 6; n++ {
		var holders []int
		for k := 1; k <= n; k++ {
			cmd := exec.Command("sh", "../../../scripts/test-shard.sh", strconv.Itoa(k)+"/"+strconv.Itoa(n), "--holds", "TestBoxPhone")
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if err == nil {
				holders = append(holders, k)
			} else if code := cmd.ProcessState.ExitCode(); code != 1 {
				t.Fatalf("test-shard.sh %d/%d --holds TestBoxPhone exited %d: %s", k, n, code, out)
			}
		}
		if len(holders) != 1 {
			t.Errorf("of %d shards, %v hold TestBoxPhone, want exactly one", n, holders)
		}
	}
}

func TestTestDockerBuildsThePhoneImageBesideTheOthersForTheShardThatHoldsTestBoxPhone(t *testing.T) {
	if line, _, _ := strings.Cut(makeRule(t, "TEST_IMAGES ="), "\n"); !strings.Contains(line, "test-shard.sh '$(SHARD)' --holds TestBoxPhone") {
		t.Errorf("TEST_IMAGES%s does not ask test-shard.sh whether the shard holds TestBoxPhone", line)
	}
	if recipe := makeRule(t, "test-docker-held:"); !strings.Contains(recipe, "$(MAKE) -s images IMAGE_TAG=$(IMAGE_TAG) IMAGES='$(TEST_IMAGES)'") {
		t.Errorf("make test-docker does not build TEST_IMAGES together:\n%s", recipe)
	}
}
