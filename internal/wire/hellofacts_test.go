package wire_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func TestAHelloCarriesFactsOnlyWhenTheRunnerHasThemAndAnOlderHelloReadsWithNone(t *testing.T) {
	plain, _ := json.Marshal(wire.Hello{Runner: "r1", Proto: wire.Proto, Build: "b1"})
	if strings.Contains(string(plain), "facts") {
		t.Errorf("a hello with no facts writes them: %s", plain)
	}
	with, _ := json.Marshal(wire.Hello{Runner: "r1", Proto: wire.Proto, Build: "b1", Facts: json.RawMessage(`{"kvm":true}`)})
	var h wire.Hello
	if err := json.Unmarshal(with, &h); err != nil || string(h.Facts) != `{"kvm":true}` {
		t.Fatalf("%s read as %+v, %v", with, h, err)
	}
	var old wire.Hello
	if err := json.Unmarshal([]byte(`{"runner":"r1","proto":14,"build":"b1"}`), &old); err != nil || len(old.Facts) != 0 {
		t.Fatalf("an older hello: %+v, %v", old, err)
	}
}
