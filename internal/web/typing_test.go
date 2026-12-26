package web

import (
	"context"
	"io"
	"testing"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/conversation"
)

func TestOnlyALineNotYetSentCountsAsTyping(t *testing.T) {
	for name, c := range map[string]struct {
		keys []string
		want bool
	}{
		"part of a line": {[]string{"hel"}, true}, "a sent line": {[]string{"hello", "\r"}, false},
		"a scroll": {[]string{"\x1b[<64;10;10M"}, false}, "nothing": {nil, false},
	} {
		k := &conversation.Keyboard{}
		s := &server{deps: Deps{Keyboard: k, Act: openSteer{}}}
		steered := false
		for _, keys := range c.keys {
			if err := s.pass(context.Background(), io.Discard, "7", websocket.MessageBinary, []byte(keys), &steered); err != nil {
				t.Fatal(err)
			}
		}
		if k.Typing("7") != c.want || k.Typing("8") {
			t.Errorf("%s: typing %v in task 7 and %v in 8, want %v and false", name, k.Typing("7"), k.Typing("8"), c.want)
		}
	}
}
