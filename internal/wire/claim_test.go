package wire_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func TestProtoExecTokenComesAfterSSHResumeAfterWarmKnownAfterBoxRepoAfterClaimAndIsTheNewestProtocol(t *testing.T) {
	if wire.ProtoClaim != wire.ProtoHeldBox+1 || wire.ProtoBoxRepo != wire.ProtoClaim+1 || wire.ProtoWarmKnown != wire.ProtoBoxRepo+1 || wire.ProtoSSHResume != wire.ProtoWarmKnown+1 || wire.ProtoExecToken != wire.ProtoSSHResume+1 || wire.Proto != wire.ProtoExecToken {
		t.Fatalf("ProtoClaim is %d, ProtoBoxRepo %d, ProtoWarmKnown %d, ProtoSSHResume %d, ProtoExecToken %d and Proto %d, want %d, %d, %d, %d, then %d for both", wire.ProtoClaim, wire.ProtoBoxRepo, wire.ProtoWarmKnown, wire.ProtoSSHResume, wire.ProtoExecToken, wire.Proto, wire.ProtoHeldBox+1, wire.ProtoHeldBox+2, wire.ProtoHeldBox+3, wire.ProtoHeldBox+4, wire.ProtoHeldBox+5)
	}
}

func TestAStartInAHeldBoxRoundTripsAndAPlainOneWritesNoIn(t *testing.T) {
	held := wire.Fence{Task: "box-b1", Run: 1, Gen: 1}
	data, err := json.Marshal(wire.TaskStart{Fence: fence, Prompt: "fix it", In: &held})
	if err != nil {
		t.Fatal(err)
	}
	var back wire.TaskStart
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&back); err != nil || back.In == nil || *back.In != held {
		t.Fatalf("%s came back as %+v, %v", data, back, err)
	}
	plain, err := json.Marshal(wire.TaskStart{Fence: fence, Prompt: "fix it"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(" "+fieldNames(t, plain)+" ", " in ") {
		t.Errorf("a plain start writes in, which a runner before ProtoClaim would reject: %s", plain)
	}
}

func TestAStartInAHeldBoxNeedsARunnerOfProtoClaim(t *testing.T) {
	held := wire.Fence{Task: "box-b1", Run: 1, Gen: 1}
	if got := (wire.TaskStart{Fence: fence, In: &held}).Needs(); got != wire.ProtoClaim {
		t.Errorf("a start in a held Box needs protocol %d, want %d", got, wire.ProtoClaim)
	}
	if got := (wire.TaskStart{Fence: fence}).Needs(); got > wire.ProtoHeldBox {
		t.Errorf("a plain start needs protocol %d, which a runner of %d could not take", got, wire.ProtoHeldBox)
	}
}
