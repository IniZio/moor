package web

import (
	"context"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
)

// typedIn is the typing on this replica after a person's keys reached the terminal of task 7.
func typedIn(t *testing.T, keys ...string) *Typing {
	t.Helper()
	y := &Typing{}
	s := &server{deps: Deps{Typing: y, Act: openSteer{}}}
	steered := false
	for _, k := range keys {
		if err := s.pass(context.Background(), io.Discard, "7", websocket.MessageBinary, []byte(k), &steered); err != nil {
			t.Fatal(err)
		}
	}
	return y
}

func TestOnlyALineNotYetSentCountsAsTyping(t *testing.T) {
	for name, c := range map[string]struct {
		keys []string
		want bool
	}{
		"part of a line": {[]string{"hel"}, true}, "a sent line": {[]string{"hello", "\r"}, false},
		"a scroll": {[]string{"\x1b[<64;10;10M"}, false}, "nothing": {nil, false},
	} {
		y := typedIn(t, c.keys...)
		if y.Now("7") != c.want || y.Now("8") {
			t.Errorf("%s: typing %v in task 7 and %v in 8, want %v and false", name, y.Now("7"), y.Now("8"), c.want)
		}
	}
}

func TestALineLeftAloneStopsCountingAsTyping(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		y := typedIn(t, "hel")
		time.Sleep(typingPause)
		if y.Now("7") {
			t.Error("a line left alone holds others back")
		}
	})
}

func TestLeavingTheTerminalEndsTheTyping(t *testing.T) {
	y := &Typing{}
	s := &server{deps: Deps{Typing: y}}
	v := s.seats.join("7", "ann", "Ann", true)
	y.keys("7", []byte("hel"))
	s.letGo(context.Background(), "7", v)
	if y.Now("7") {
		t.Error("a closed terminal holds lines back")
	}
}
