package docker

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestOnRealDockerARestartedRunnerRemovesTheOldReleasedTagsAndKeepsTheRest(t *testing.T) {
	cfg := adapter(t)
	repo := cfg.Prefix + ".local/box"
	build := func(tag string, released bool) {
		args := []string{"build", "-q", "-t", repo + ":" + tag}
		if released {
			args = append(args, "--label", releasedSource+"=https://github.com/IniZio/moor")
		}
		cmd := exec.Command("docker", append(args, "-")...)
		cmd.Stdin = strings.NewReader("FROM scratch\nLABEL moorft.tag=" + tag + "\n")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v: %s", tag, err, out)
		}
		t.Cleanup(func() { _, _ = exec.Command("docker", "rmi", repo+":"+tag).CombinedOutput() })
	}
	for _, tag := range []string{"r2", "r1", "r0", "used"} {
		build(tag, true)
	}
	build("local", false)
	sh(t, "docker", "create", "--name", cfg.Prefix+"-user", "--entrypoint", "/none", repo+":used")
	t.Cleanup(func() { _, _ = exec.Command("docker", "rm", "-f", cfg.Prefix+"-user").CombinedOutput() })
	tags := func() []string {
		out := sh(t, "docker", "image", "ls", "--format", "{{.Tag}}", repo)
		got := strings.Fields(out)
		slices.Sort(got)
		return got
	}
	before := tags()
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.RemoveOldImages(context.Background(), Images{Box: repo + ":r2"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	after := tags()
	t.Logf("tags of %s before one pass %v, after %v, removed %+v", repo, before, after, got)
	if want := []string{"local", "r2", "used"}; !slices.Equal(after, want) {
		t.Fatalf("tags left %v, want %v: the old released tags go, the named, the used and the local build stay", after, want)
	}
	if len(got) != 2 {
		t.Fatalf("RemoveOldImages told %+v, want the two old released tags", got)
	}
}
