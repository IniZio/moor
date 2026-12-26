package web

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

func domainPerson(s string) domain.Person { return domain.Person(s) }

func TestTheMessageBoxShutsForEveryoneButTheOneWhoHoldsTheKeyboard(t *testing.T) {
	form := messageView{Mode: messageForm, Placeholder: "Message the agent"}
	for _, c := range []struct {
		name           string
		holder, viewer string
		want           messageMode
	}{
		{"the holder", "sam", "sam", messageForm},
		{"someone else", "sam", "mia", messageHeld},
		{"nobody holds it", "", "mia", messageForm},
	} {
		if got := form.heldBy(domainPerson(c.holder), domainPerson(c.viewer), "Sam").Mode; got != c.want {
			t.Errorf("%s: mode %q, want %q", c.name, got, c.want)
		}
	}
	if got := (messageView{Mode: messageGone}).heldBy("sam", "mia", "Sam").Mode; got != messageGone {
		t.Errorf("a gone line became %q", got)
	}
}

func TestAShutMessageBoxIsDisabledWithADisabledSendAndSaysWhoHasTheKeyboard(t *testing.T) {
	v := runView{Message: messageView{Mode: messageForm}.heldBy("sam", "mia", "Sam")}
	var out strings.Builder
	if err := messageBox(v).Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	html := out.String()
	for _, want := range []string{"Sam has the keyboard.", "disabled", `id="msg"`} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in %s", want, html)
		}
	}
	if !strings.Contains(html, "disabled>Send") {
		t.Errorf("a shut box has no disabled Send button: %s", html)
	}
}

func TestAChangeOfHandsRedrawsThePageOfAFeedThatWatches(t *testing.T) {
	s := &server{deps: Deps{Keyboard: &conversation.Keyboard{}}}
	f := &runFeed{s: s, id: "7", page: true}
	if _, name := s.deps.Keyboard.Holder("7"); name != f.seat {
		t.Fatal("a fresh feed starts at the seat as it is")
	}
	s.deps.Keyboard.Join("7", "sam", "Sam", true)
	if _, name := s.deps.Keyboard.Holder("7"); name == f.seat {
		t.Error("taking the seat is a change the feed sees")
	}
}
