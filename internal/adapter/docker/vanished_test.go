package docker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// listingHost puts a docker on the PATH that lists the containers t1-desk and t2-desk, then on inspect describes only
// t1-desk and writes stderr to its stderr, failing when stderr is not empty, as docker does for the names it lacks.
func listingHost(t *testing.T, stderr string) {
	t.Helper()
	dir := t.TempDir()
	desk := `{"Name":"/moorft-list-t1-desk","Config":{"Labels":{"moor.part":"desk","moor.task":"t1","moor.run":"1","moor.gen":"1"}},"State":{"Status":"running","Running":true}}`
	inspect := "echo '[" + desk + "]'"
	if stderr != "" {
		inspect += "; printf '%s\\n' '" + strings.ReplaceAll(stderr, "\n", "' '") + "' >&2; exit 1"
	}
	script := "#!/bin/sh\ncase \"$1 $2\" in\n\"ps -a\") printf 'id1\\nid2\\n';;\n\"container inspect\") " + inspect + ";;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func newLister(t *testing.T) *Docker {
	t.Helper()
	d, err := New(Config{Prefix: "moorft-list"})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestAContainerRemovedBetweenTheListingAndItsInspectIsLeftOutOfTheListing(t *testing.T) {
	listingHost(t, "Error response from daemon: No such container: id2")
	got, err := newLister(t).List(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 1 || got[0].Key.Task != "t1" || len(got[0].Containers) != 1 || got[0].Containers[0].Name != "moorft-list-t1-desk" {
		t.Fatalf("listed %+v, want t1's desk alone", got)
	}
}

func TestAnInspectThatFailsForAnotherReasonFailsTheListing(t *testing.T) {
	listingHost(t, "Error response from daemon: No such container: id2\nCannot connect to the Docker daemon")
	if got, err := newLister(t).List(context.Background()); err == nil || !strings.Contains(err.Error(), "Cannot connect") {
		t.Fatalf("listed %+v, %v, want the daemon's error", got, err)
	}
}
