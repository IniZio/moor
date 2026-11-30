package wire_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

// Before named Boxes, as a peer of ProtoLazyBox declares them.
type (
	lazyBoxStop  struct{ wire.Fence }
	lazyBoxStart struct {
		wire.Fence
		Spec *wire.BoxSpec `json:"spec,omitempty"`
	}
)

func strictly(data []byte, v any) error {
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("strict decode: %w", err)
	}
	return nil
}

func TestNamedBoxMessagesRoundTrip(t *testing.T) {
	const web = "web"
	cases := []struct {
		name   string
		msg    any
		fields string
	}{
		{"box.start of a fresh named Box", &wire.BoxStart{Fence: fence, Name: web, Fresh: true, Spec: &boxSpec}, "fresh gen name run spec task"},
		{"box.stop of one Box", &wire.BoxStop{Fence: fence, Name: web}, "gen name run task"},
		{"box answer of a named Box", &wire.BoxAnswer{Name: web, Reach: "rootless@t1-box-web", Tree: "/workspace", Box: wire.BoxStarted}, "box name reach tree"},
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

func TestAMessageForTheMainBoxReadsOnAPeerBeforeNamedBoxes(t *testing.T) {
	const main = ""
	for _, c := range []struct {
		msg, old any
	}{
		{wire.BoxStart{Fence: fence, Name: main, Spec: &boxSpec}, &lazyBoxStart{}},
		{wire.BoxStop{Fence: fence}, &lazyBoxStop{}},
	} {
		data, err := json.Marshal(c.msg)
		if err != nil {
			t.Fatal(err)
		}
		if err := strictly(data, c.old); err != nil {
			t.Errorf("%T for main does not read on a peer before named Boxes: %v", c.msg, err)
		}
	}
	named, err := json.Marshal(wire.BoxStart{Fence: fence, Name: "web"})
	if err != nil {
		t.Fatal(err)
	}
	if err := strictly(named, &lazyBoxStart{}); err == nil {
		t.Error("a peer before named Boxes read a named box.start, so the ProtoNamedBox gate guards nothing")
	}
}

func TestAMessageFromAPeerBeforeNamedBoxesIsAboutMain(t *testing.T) {
	var start wire.BoxStart
	if err := strictly([]byte(`{"task":"t1","run":1,"gen":1}`), &start); err != nil || start.Fresh || start.Name != "" {
		t.Errorf("%+v, %v: a box.start with no name starts main, which domain.ParseBoxName reads from \"\"", start, err)
	}
	var stop wire.BoxStop
	if err := strictly([]byte(`{"task":"t1","run":1,"gen":1}`), &stop); err != nil || stop.Name != "" {
		t.Errorf("%+v, %v: a box.stop with no name stops every Box", stop, err)
	}
	var answer wire.BoxAnswer
	if err := strictly([]byte(`{"box":"running"}`), &answer); err != nil || answer.Name != "" || answer.Reach != "" || answer.Tree != "" {
		t.Errorf("%+v, %v: an answer with no name is about main", answer, err)
	}
}

func TestNamedBoxIsAfterLazyBoxAndProtoIsNotYetBumped(t *testing.T) {
	if wire.ProtoNamedBox != wire.ProtoLazyBox+1 || wire.Proto != wire.ProtoLazyBox {
		t.Fatalf("ProtoNamedBox %d, Proto %d: the runner shard bumps Proto once it serves names", wire.ProtoNamedBox, wire.Proto)
	}
}
