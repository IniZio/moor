package docker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sliceHost is a docker that answers info with the driver and logs every call.
func sliceHost(t *testing.T, driver string) string {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\necho \"$*\" >> " + dir + "/calls\n[ \"$1\" = info ] && echo " + driver + "\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return filepath.Join(dir, "calls")
}

func sliceCalls(t *testing.T, driver string) string {
	t.Helper()
	calls := sliceHost(t, driver)
	d, err := New(Config{Prefix: "moorft-slice"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, args := range [][]string{
		{"create", "--name", "part-1", "img"},
		{"run", "--rm", "--name", "golden-1", "img"},
		{"volume", "create", "v1"},
	} {
		if _, err := d.run(ctx, args...); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestContainersARunnerCreatesOrRunsGoUnderTheBoxSliceOnASystemdDocker(t *testing.T) {
	got := sliceCalls(t, "systemd")
	for _, want := range []string{"create --cgroup-parent moor-boxes.slice --name part-1 img\n", "run --cgroup-parent moor-boxes.slice --rm --name golden-1 img\n", "volume create v1\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("docker was called with\n%s\nwant %q", got, want)
		}
	}
	if n := strings.Count(got, "info "); n != 1 {
		t.Errorf("%d docker info reads, want one", n)
	}
}

func TestContainersGoUnderNoSliceOnACgroupfsDocker(t *testing.T) {
	if got := sliceCalls(t, "cgroupfs"); strings.Contains(got, "--cgroup-parent") {
		t.Errorf("docker was called with\n%s\nwant no --cgroup-parent", got)
	}
}
