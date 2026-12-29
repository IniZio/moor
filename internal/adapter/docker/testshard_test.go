package docker

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// shardNames asks test-shard.sh for the tests shard k of n holds, with a go on PATH that lists these tests and runs none.
func shardNames(t *testing.T, bin string, k, n int) []string {
	t.Helper()
	cmd := exec.Command("sh", "../../../scripts/test-shard.sh", fmt.Sprintf("%d/%d", k, n), "./pkg/...")
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("test-shard.sh %d/%d: %v", k, n, err)
	}
	return strings.Fields(string(out))
}

// listingGo puts a go on PATH that lists these tests and runs none, and gives the directory it lives in.
func listingGo(t *testing.T, names []string) string {
	t.Helper()
	bin := t.TempDir()
	list := "#!/bin/sh\nprintf '%s\\n' " + strings.Join(names, " ") + " 'ok  \tpkg\t0.1s'\n"
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(list), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// shardsOf maps each test to the shards of n that hold it.
func shardsOf(t *testing.T, bin string, n int) map[string][]int {
	t.Helper()
	held := map[string][]int{}
	for k := 1; k <= n; k++ {
		for _, name := range shardNames(t, bin, k, n) {
			held[name] = append(held[name], k)
		}
	}
	return held
}

// besides gives the tests held by a shard that holds name, other than name.
func besides(held map[string][]int, name string) []string {
	var out []string
	for other, shards := range held {
		if other != name && len(shards) > 0 && len(held[name]) > 0 && shards[0] == held[name][0] {
			out = append(out, other)
		}
	}
	return out
}

// TestBoxPhone is 7 to 10 minutes alone, and any test beside it on the same 4 CPUs slows its phone starts,
// so the shard that holds it holds nothing else, and every other test lands on exactly one of the rest.
func TestTheShardThatHoldsTestBoxPhoneHoldsNothingElse(t *testing.T) {
	all := []string{"TestBoxPhone"}
	for i := 0; i < 60; i++ {
		all = append(all, fmt.Sprintf("TestCase%02d", i))
	}
	bin := listingGo(t, all)
	for n := 2; n <= 6; n++ {
		held := shardsOf(t, bin, n)
		for _, name := range all {
			if len(held[name]) != 1 {
				t.Errorf("of %d shards, %v hold %s, want exactly one", n, held[name], name)
			}
		}
		if beside := besides(held, "TestBoxPhone"); len(beside) != 0 {
			t.Errorf("of %d shards, the shard that holds TestBoxPhone also holds %v", n, beside)
		}
	}
}

// The CI matrix names every shard of one count, so no test is left to a shard that does not run.
func TestTheCIMatrixRunsEveryShardOfOneCount(t *testing.T) {
	text, err := os.ReadFile("../../../.github/workflows/ci.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^\s+shard: \[(.*)\]$`).FindStringSubmatch(string(text))
	if m == nil {
		t.Fatal("ci.yaml has no shard matrix")
	}
	shards := regexp.MustCompile(`"(\d+)/(\d+)"`).FindAllStringSubmatch(m[1], -1)
	for i, s := range shards {
		if k, _ := strconv.Atoi(s[1]); k != i+1 || s[2] != strconv.Itoa(len(shards)) {
			t.Errorf("shard %d of the CI matrix is %s/%s, want %d/%d", i+1, s[1], s[2], i+1, len(shards))
		}
	}
	if len(shards) == 0 {
		t.Error("the CI shard matrix is empty")
	}
}

// A shard builds its task images from the layers the last develop release pushed, which only a buildx builder reads.
func TestTheTaskImagesBuildFromTheReleaseLayerCacheWhenCIAsksForIt(t *testing.T) {
	if recipe := makeRule(t, "images:"); !strings.Contains(recipe, "$(IMAGE_BUILD) ") {
		t.Errorf("make images does not build with IMAGE_BUILD:\n%s", recipe)
	}
	build, _, _ := strings.Cut(makeRule(t, "IMAGE_BUILD ="), "\n")
	for _, want := range []string{"$(IMAGE_CACHE_FROM)", "buildx build --builder $(IMAGE_BUILDER) --load"} {
		if !strings.Contains(build, want) {
			t.Errorf("IMAGE_BUILD does not contain %q:\n%s", want, build)
		}
	}
	text, err := os.ReadFile("../../../.github/workflows/ci.yaml")
	if err != nil {
		t.Fatal(err)
	}
	shard := strings.SplitN(string(text), "\n  test-docker-shard:", 2)
	if len(shard) != 2 {
		t.Fatal("ci.yaml has no test-docker-shard job")
	}
	job, _, _ := strings.Cut(shard[1], "\n  test-docker:")
	for _, want := range []string{"docker/setup-buildx-action@", "IMAGE_CACHE_FROM=", "IMAGE_BUILDER:"} {
		if !strings.Contains(job, want) {
			t.Errorf("the test-docker-shard job does not contain %q", want)
		}
	}
}
