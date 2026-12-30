package wire_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func TestProtoHeldBoxComesAfterBoxSSHAndIsTheNewestProtocol(t *testing.T) {
	if wire.ProtoHeldBox != wire.ProtoBoxSSH+1 || wire.Proto != wire.ProtoHeldBox {
		t.Fatalf("ProtoHeldBox is %d and Proto %d, want %d for both", wire.ProtoHeldBox, wire.Proto, wire.ProtoBoxSSH+1)
	}
}

// A box.make reads back whole under the strict decoding both ends use, and a body an old peer would not know is refused.
func TestABoxMakeRoundTripsUnderStrictDecoding(t *testing.T) {
	sent := wire.BoxMake{
		Fence:   wire.Fence{Task: "box-7", Run: 1, Gen: 1},
		Proxies: wire.ProxyAccess{Portal: "http://portal.invalid", BoxToken: "box.t"},
		Images:  &wire.Images{Box: "moor-box:1", Relay: "moor-relay:1", Proxy: "moor-proxy:1"},
	}
	data, err := json.Marshal(sent)
	if err != nil {
		t.Fatal(err)
	}
	var got wire.BoxMake
	if err := strictly(data, &got); err != nil || !reflect.DeepEqual(got, sent) {
		t.Fatalf("box.make read back %+v, %v, want %+v", got, err, sent)
	}
	if err := strictly(data, &wire.TaskStop{}); err == nil {
		t.Fatal("a box.make body read as a task.stop, whose reader knows no proxies or images")
	}
	if wire.KindBoxMake != "box.make" {
		t.Fatalf("the op is %q, want box.make", wire.KindBoxMake)
	}
}
