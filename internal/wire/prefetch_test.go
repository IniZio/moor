package wire_test

import (
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func TestAPrefetchStartRoundTripsItsListAndAnOlderStartWritesNone(t *testing.T) {
	in := wire.TaskStart{Fence: wire.Fence{Task: "t1", Run: 1, Gen: 1}, Prefetch: true, Repos: []wire.RepoStart{{Repo: wire.Repo{Host: "github.com", Path: "o/r"}, Commit: "abc"}}}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out wire.TaskStart
	if err := json.Unmarshal(b, &out); err != nil || !out.Prefetch || len(out.Repos) != 1 || out.Repos[0].Commit != "abc" {
		t.Fatalf("round trip gave %+v, %v", out, err)
	}
	plain, err := json.Marshal(wire.TaskStart{})
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]any
	if err := json.Unmarshal(plain, &keys); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"prefetch", "repos"} {
		if _, ok := keys[k]; ok {
			t.Errorf("a start with no list writes %q", k)
		}
	}
	if wire.ProtoPrefetch != wire.ProtoBoxExec+1 || wire.Proto < wire.ProtoPrefetch {
		t.Fatalf("ProtoPrefetch %d, Proto %d: a runner that reads Prefetch speaks ProtoPrefetch", wire.ProtoPrefetch, wire.Proto)
	}
}
