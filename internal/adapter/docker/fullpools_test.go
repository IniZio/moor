package docker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fullPoolsHost is a docker whose default address pools are full: it creates a network only when the create names
// its subnet.
func fullPoolsHost(t *testing.T) (dir string) {
	t.Helper()
	dir = t.TempDir()
	script := "#!/bin/sh\nd=" + dir + "\ncase \"$1 $2\" in\n" +
		"\"network create\") echo \"$*\" >> $d/creates; case \" $* \" in *' --subnet '*) ;; *) echo 'Error response from daemon: all predefined address pools have been fully subnetted' >&2; exit 1;; esac;;\n" +
		"\"network inspect\") echo '[{\"Name\":\"'\"$3\"'\",\"Labels\":{},\"IPAM\":{\"Config\":[{\"Subnet\":\"10.213.0.0/24\"}]}}]';;\n" +
		"esac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

func TestATaskGetsItsNetworksWhenDockersDefaultPoolsAreFull(t *testing.T) {
	dir := fullPoolsHost(t)
	d, err := New(Config{Prefix: "moorft-pool"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.ensureNetworks(context.Background(), Spec{Key: Key{Task: "t1", Run: 1, Gen: 1}}); err != nil {
		t.Fatalf("networks: %v, want all three made from moor's own subnets", err)
	}
	creates := readLines(t, filepath.Join(dir, "creates"))
	if len(creates) != 3 {
		t.Fatalf("network create ran %d times, want once per network: %q", len(creates), creates)
	}
	for _, c := range creates {
		if !strings.Contains(" "+c+" ", " --subnet ") {
			t.Errorf("%q leaves the subnet to Docker's default pools", c)
		}
	}
}
