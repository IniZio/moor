package wire_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func TestBoxSleepMessagesRoundTripWithTheirFields(t *testing.T) {
	swap := uint64(13 << 30)
	for _, m := range []struct {
		name   string
		msg    any
		fields string
	}{
		{"box.sleep", &wire.BoxSleep{Fence: fence, Name: "api"}, "gen name run task"},
		{"box.sleep reply", &wire.BoxSleepReply{Boxes: []wire.BoxSlept{{Name: "api", Memory: 24 << 20, Swap: 333 << 20}}}, "boxes"},
		{"box.start reply that woke", &wire.BoxStartReply{Woke: true}, "started woke"},
		{"runner.report reply with swap", &wire.RunnerReportReply{MemAvailable: 20, SwapFree: &swap}, "mem_available swap_free"},
	} {
		data, err := json.Marshal(m.msg)
		if err != nil {
			t.Fatalf("%s: %v", m.name, err)
		}
		back := reflect.New(reflect.TypeOf(m.msg).Elem()).Interface()
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(back); err != nil || !reflect.DeepEqual(back, m.msg) {
			t.Errorf("%s: %s came back as %+v, %v", m.name, data, back, err)
		}
		if got := fieldNames(t, data); got != m.fields {
			t.Errorf("%s: fields %q, want %q", m.name, got, m.fields)
		}
	}
}

// An ordinary start reply and a report from a host with no readable swap carry nothing new, so a peer that decodes
// strictly reads what it read before.
func TestAStartOrReportReplyWithNothingNewAddsNoField(t *testing.T) {
	data, err := json.Marshal(wire.BoxStartReply{Started: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := fieldNames(t, data); got != "started" {
		t.Errorf("a start reply has fields %q, want started alone", got)
	}
	data, err = json.Marshal(wire.RunnerReportReply{MemAvailable: 20})
	if err != nil {
		t.Fatal(err)
	}
	if got := fieldNames(t, data); got != "mem_available" {
		t.Errorf("a report reply with no swap has fields %q, want mem_available alone", got)
	}
}

func TestProtoBoxSleepComesAfterPartReviveAndIsTheNewestProtocol(t *testing.T) {
	if wire.ProtoBoxSleep != wire.ProtoPartRevive+1 || wire.Proto < wire.ProtoBoxSleep {
		t.Fatalf("ProtoBoxSleep is %d and Proto %d, want %d and no less", wire.ProtoBoxSleep, wire.Proto, wire.ProtoPartRevive+1)
	}
}

func TestAnOldRunnersReportReadsAsSwapNotKnownAndNoSwapStaysZero(t *testing.T) {
	var old, none wire.RunnerReportReply
	if err := json.Unmarshal([]byte(`{"mem_available":20}`), &old); err != nil || old.SwapFree != nil {
		t.Fatalf("a reply with no swap_free reads as %v, %v, want not known", old.SwapFree, err)
	}
	if err := json.Unmarshal([]byte(`{"mem_available":20,"swap_free":0}`), &none); err != nil || none.SwapFree == nil || *none.SwapFree != 0 {
		t.Fatalf("a reply of swap_free 0 reads as %v, %v, want known and zero", none.SwapFree, err)
	}
}
