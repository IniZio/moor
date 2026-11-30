package wire_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

var boxSpec = wire.BoxSpec{
	Repo: repo, Ref: "main", Commit: "abc", Setup: "make setup",
	Proxies: wire.ProxyAccess{Portal: "https://portal.example.com", BoxToken: "box.a"},
	BoxEnv:  []wire.EnvVar{{Name: "CI", Value: "1"}},
	Images:  &wire.Images{Box: "registry.example.org/box:2"},
	Warm:    &warm,
}

func TestLazyBoxMessagesRoundTrip(t *testing.T) {
	cases := []struct {
		name   string
		msg    any
		fields string
	}{
		{"lazy task.start", &wire.TaskStart{Fence: fence, Prompt: "what does it do", SecretRules: json.RawMessage(`[]`), LazyBox: true}, "budget commit gen harness lazy_box model_token prompt proxies repo run secret_rules skills task"},
		{"box.start with a spec", &wire.BoxStart{Fence: fence, Spec: &boxSpec}, "gen run spec task"},
		{"box.start reply of a new Box", &wire.BoxStartReply{Started: true, Created: true, CheckedOut: "main at 5f0e2b1"}, "checked_out created started"},
		{"box.start reply of a failed setup", &wire.BoxStartReply{Started: true, SetupFailed: "make: *** [setup] Error 2"}, "setup_failed started"},
	}
	for _, c := range cases {
		data, err := json.Marshal(c.msg)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		back := reflect.New(reflect.TypeOf(c.msg).Elem()).Interface()
		dec := json.NewDecoder(strings.NewReader(string(data)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(back); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !reflect.DeepEqual(back, c.msg) {
			t.Errorf("%s: %+v came back as %+v", c.name, c.msg, back)
		}
		if got := fieldNames(t, data); got != c.fields {
			t.Errorf("%s: fields %q, want %q", c.name, got, c.fields)
		}
	}
}

func TestAMessageFromAPeerBeforeLazyBoxReadsAsToday(t *testing.T) {
	var start wire.TaskStart
	if err := json.Unmarshal([]byte(`{"task":"t1","run":1,"gen":1,"prompt":"fix it"}`), &start); err != nil || start.LazyBox {
		t.Fatalf("%+v, %v: a task.start without lazy_box starts the Box with the task", start, err)
	}
	var box wire.BoxStart
	if err := json.Unmarshal([]byte(`{"task":"t1","run":1,"gen":1}`), &box); err != nil || box.Spec != nil {
		t.Fatalf("%+v, %v: a box.start without a spec wakes the Box the task already has", box, err)
	}
	var reply wire.BoxStartReply
	if err := json.Unmarshal([]byte(`{"started":true}`), &reply); err != nil || !reply.Started || reply.Created || reply.CheckedOut != "" || reply.SetupFailed != "" {
		t.Fatalf("%+v, %v: a reply without the new fields is a Box that woke", reply, err)
	}
}

func TestAPlainTaskStartAndBoxStartWriteNothingForLazyBox(t *testing.T) {
	for _, msg := range []any{wire.TaskStart{Fence: fence, Prompt: "fix it"}, wire.BoxStart{Fence: fence}, wire.BoxStartReply{Started: true}} {
		data, err := json.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"lazy_box", "spec", "created", "checked_out", "setup_failed"} {
			if strings.Contains(" "+fieldNames(t, data)+" ", " "+field+" ") {
				t.Errorf("%T writes %s, which a peer before lazy Box would reject", msg, field)
			}
		}
	}
}

func TestLazyBoxIsTheNewestProtocol(t *testing.T) {
	if wire.ProtoLazyBox <= wire.ProtoBox {
		t.Fatalf("ProtoLazyBox %d is not after ProtoBox %d", wire.ProtoLazyBox, wire.ProtoBox)
	}
}
