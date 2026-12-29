package wire_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func TestARevivingTaskStartRoundTripsAndAPlainOneWritesNoRevive(t *testing.T) {
	data, err := json.Marshal(wire.TaskStart{Fence: fence, Prompt: "fix it", Revive: true})
	if err != nil {
		t.Fatal(err)
	}
	var back wire.TaskStart
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&back); err != nil || !back.Revive {
		t.Fatalf("%s came back as %+v, %v", data, back, err)
	}
	plain, err := json.Marshal(wire.TaskStart{Fence: fence, Prompt: "fix it"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(" "+fieldNames(t, plain)+" ", " revive ") {
		t.Errorf("a plain start writes revive, which a runner before ProtoRevive would reject: %s", plain)
	}
}

// The portal tells a runner that revives from one that would remove the exited desk and make it anew by its protocol.
func TestReviveIsTheNewestProtocol(t *testing.T) {
	if wire.ProtoRevive <= wire.ProtoExecWatch || wire.Proto < wire.ProtoRevive {
		t.Fatalf("ProtoRevive %d is not after ProtoExecWatch %d, or this build speaks %d", wire.ProtoRevive, wire.ProtoExecWatch, wire.Proto)
	}
}
