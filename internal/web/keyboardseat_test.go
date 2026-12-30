package web

import (
	"context"
	"testing"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

// Mia steers task 7's terminal through the replica without its link. The replica with the link, whose machine control
// reads the same keyboard, holds her seat and hears that she is in the middle of a line, and lets both go once her
// terminal closes; the replica without the link keeps neither.
func TestKeysTypedThroughTheReplicaWithoutTheLinkMeetTheKeyboardOfTheOneWithIt(t *testing.T) {
	far, near := &conversation.Keyboard{}, &conversation.Keyboard{}
	hd := askDeps(&questions{}, steerable{&keyboard{}})
	hd.Keyboard = far
	holder := askServer(t, hd)
	nd := askDeps(&questions{}, farTerms{holder: holder.URL})
	nd.Keyboard = near
	mia := steerAs(t, askServer(t, nd), "Mia")
	if err := mia.Write(context.Background(), websocket.MessageBinary, []byte("half-a-line")); err != nil {
		t.Fatal(err)
	}
	eventually(t, "Mia in the middle of a line on the replica with the link", func() bool { return far.Typing("7") })
	if person, _ := far.Holder("7"); person != "Mia" || near.Typing("7") {
		t.Fatalf("the seat on the replica with the link is %q, typing on the one without: %v", person, near.Typing("7"))
	}
	_ = mia.Close(websocket.StatusNormalClosure, "")
	eventually(t, "Mia's seat let go", func() bool { person, _ := far.Holder("7"); return person == "" && !far.Typing("7") })
	if person, _ := near.Holder("7"); person != "" {
		t.Errorf("the replica without the link holds a seat for %q", person)
	}
}

// Ana's page feed on the replica without the link redraws as Mia takes the keyboard there and as she lets it go.
func TestAPageOnTheReplicaWithoutTheLinkSeesTheKeyboardChangeHands(t *testing.T) {
	hd := askDeps(&questions{}, steerable{&keyboard{}})
	holder := askServer(t, hd)
	nd := askDeps(&questions{}, farTerms{holder: holder.URL})
	cfg := Config{UserHeader: "X-User", InternalSecret: "s3cret"}
	ana := context.WithValue(context.Background(), personKey{}, domain.Person("Ana"))
	h, err := New(cfg, nd)
	if err != nil {
		t.Fatal(err)
	}
	f := &runFeed{s: newServer(cfg, nd), id: "7", page: true}
	mia := steerAs(t, timedServer(t, h), "Mia")
	if !f.handsChanged(ana) || f.seat != "Mia" {
		t.Fatalf("Ana's feed sees the seat as %q after Mia took it", f.seat)
	}
	_ = mia.Close(websocket.StatusNormalClosure, "")
	eventually(t, "Ana's feed sees Mia let go", func() bool { return f.handsChanged(ana) && f.seat == "" })
}
