package wire_test

import (
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func TestForgeCloneFollowsTheResultFiles(t *testing.T) {
	if wire.ProtoForgeClone != wire.ProtoResultFiles+1 || wire.Proto < wire.ProtoForgeClone {
		t.Fatalf("ProtoForgeClone %d, Proto %d: a runner that serves forge.clone speaks ProtoForgeClone", wire.ProtoForgeClone, wire.Proto)
	}
	if wire.KindForgeClone != "forge.clone" {
		t.Fatalf("kind %q is renamed", wire.KindForgeClone)
	}
}

func TestForgeCloneMessagesCarryTheseFields(t *testing.T) {
	cases := []struct {
		name   string
		msg    any
		fields string
	}{
		{"forge.clone", wire.ForgeClone{Fence: fence, Repo: wire.RepoStart{Repo: wire.Repo{Host: "github.com", Path: "a/b"}, Ref: "main"}, Images: &wire.Images{Box: "b"}}, "gen images repo run task"},
		{"forge.clone answer", wire.ForgeCloneReply{Dir: "b", Commit: "c"}, "commit dir"},
	}
	for _, c := range cases {
		data, err := json.Marshal(c.msg)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := fieldNames(t, data); got != c.fields {
			t.Errorf("%s: fields %q, want %q", c.name, got, c.fields)
		}
	}
}
