package docker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// removingHost is a docker whose rm of t1's desk answers rmErr while the desk stays listed twice, logging calls to a file.
func removingHost(t *testing.T, rmErr string) string {
	t.Helper()
	dir := t.TempDir()
	desk := `{"Name":"/moorft-down-t1-desk","Config":{"Labels":{"moor.part":"desk","moor.task":"t1","moor.run":"1","moor.gen":"1"}},"State":{"Status":"removing"}}`
	script := "#!/bin/sh\nd=" + dir + "\necho \"$*\" >> $d/calls\ncase \"$1 $2\" in\n" +
		"\"ps -a\") n=$(cat $d/ps 2>/dev/null || echo 0); echo $((n+1)) > $d/ps; [ \"$n\" -lt 2 ] && echo id1;;\n" +
		"\"container inspect\") echo '[" + desk + "]';;\n" +
		"\"container rm\") echo '" + rmErr + "' >&2; exit 1;;\n" +
		"\"network ls\") echo net1;;\n\"network inspect\") echo '[{\"Name\":\"moorft-down-t1-net\"}]';;\n" +
		"\"volume ls\") echo vol1;;\n\"volume inspect\") echo '[{\"Name\":\"moorft-down-t1-workspace\"}]';;\n" +
		"esac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return filepath.Join(dir, "calls")
}

func downT1(t *testing.T) error {
	t.Helper()
	d, err := New(Config{Prefix: "moorft-down"})
	if err != nil {
		t.Fatal(err)
	}
	return d.Down(context.Background(), Key{Task: "t1", Run: 1, Gen: 1})
}

func TestADownMeetingARemovalInProgressWaitsForItThenRemovesTheNetworksAndVolumes(t *testing.T) {
	calls := removingHost(t, "Error response from daemon: removal of container moorft-down-t1-desk is already in progress")
	if err := downT1(t); err != nil {
		t.Fatalf("down: %v", err)
	}
	got, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"network rm moorft-down-t1-net", "volume rm moorft-down-t1-workspace"} {
		if !strings.Contains(string(got), want+"\n") {
			t.Errorf("docker was called with\n%s\nwant %q", got, want)
		}
	}
}

func TestADownWhoseContainerRemovalFailsForAnotherReasonFails(t *testing.T) {
	removingHost(t, "Cannot connect to the Docker daemon")
	if err := downT1(t); err == nil || !strings.Contains(err.Error(), "Cannot connect") {
		t.Fatalf("down: %v, want the daemon's error", err)
	}
}
