package conversation

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestALineLeftAloneStopsCountingAsTyping(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := &Keyboard{}
		k.Keys("7", []byte("hel"))
		time.Sleep(typingPause - time.Second)
		if !k.Typing("7") {
			t.Error("a line under way holds nothing back")
		}
		time.Sleep(time.Second)
		if k.Typing("7") {
			t.Error("a line left alone holds others back")
		}
	})
}

func TestLeavingTheTerminalEndsTheTyping(t *testing.T) {
	k := &Keyboard{}
	v := k.Join("7", "ann", "Ann", true)
	k.Keys("7", []byte("hel"))
	New(Deps{Keyboard: k}).Leave(context.Background(), "7", v)
	if k.Typing("7") {
		t.Error("a closed terminal holds lines back")
	}
}
