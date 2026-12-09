package docker

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// netOnlyHost is a docker that holds t1's desk and the networks of t1 and t2, as a host does after t2's start failed
// between its networks and its containers.
func netOnlyHost(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	desk := `{"Name":"/moorft-net-t1-desk","Config":{"Labels":{"moor.part":"desk","moor.task":"t1","moor.run":"1","moor.gen":"1"}},"State":{"Status":"running","Running":true}}`
	nets := "t1,1,1,net-inner\nt1,1,1,net-egress\nt2,3,2,net-inner\nt2,3,2,net-desknet\n"
	script := "#!/bin/sh\ncase \"$1 $2\" in\n\"ps -a\") echo id1;;\n\"container inspect\") echo '[" + desk + "]';;\n" +
		"\"network ls\") printf '" + nets + "';;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestATaskHoldingOnlyNetworksIsListedSoItCanBeReleased(t *testing.T) {
	netOnlyHost(t)
	d, err := New(Config{Prefix: "moorft-net"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.List(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("listed %+v, want t1 and t2", got)
	}
	if got[0].Key != (Key{Task: "t1", Run: 1, Gen: 1}) || len(got[0].Containers) != 1 {
		t.Errorf("t1 listed as %+v, want its desk", got[0])
	}
	if got[1].Key != (Key{Task: "t2", Run: 3, Gen: 2}) || len(got[1].Containers) != 0 || len(got[1].Missing()) != len(deskParts) {
		t.Errorf("t2 listed as %+v, want its networks' key and every part missing", got[1])
	}
}
