package conversation

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// desk is task 7 and its session: on this replica, or on the one far names.
type desk struct {
	state domain.State
	far   string
	typed []string
	// said is what went through another replica, and kept the rows of the conversation.
	said []string
	kept []domain.MessageData
	asks []domain.Ask
	// echoed is each typed line Echo posted, as "<line id> <by>: <text>".
	echoed []string
}

func (d *desk) Typed(_ context.Context, _ domain.TaskID, by domain.Person, text, line string) {
	d.echoed = append(d.echoed, line+" "+string(by)+": "+text)
}

func (d *desk) Load(context.Context, domain.TaskID) (domain.Task, error) {
	return domain.Task{ID: "7", State: d.state}, nil
}

func (*desk) Steer(context.Context, domain.TaskID) (task.Outcome, error) { return task.Outcome{}, nil }

func (*desk) PersonWantsSlot(context.Context, domain.TaskID) (task.Outcome, error) {
	return task.Outcome{}, nil
}

func (*desk) Reopen(context.Context, domain.TaskID, domain.MessageData) (task.Outcome, error) {
	return task.Outcome{}, domain.ErrRefused
}

func (d *desk) TermHolder(context.Context, domain.TaskID) (string, bool, error) {
	return d.far, d.far == "", nil
}

func (d *desk) Type(_ context.Context, _ domain.TaskID, text, _ string) (string, error) {
	d.typed = append(d.typed, text)
	return "", nil
}

func (d *desk) TypeHeld(ctx context.Context, id domain.TaskID, text, line string) (string, error) {
	return d.Type(ctx, id, text, line)
}

func (d *desk) SayAt(_ context.Context, holder string, _ domain.TaskID, by domain.Person, text string) (bool, error) {
	d.said = append(d.said, holder+" "+string(by)+": "+text)
	return false, nil
}

func (d *desk) TypeAt(_ context.Context, holder string, _ domain.TaskID, by domain.Person, text string) (bool, error) {
	d.said = append(d.said, holder+" "+string(by)+" types: "+text)
	return false, nil
}

func (d *desk) RecordMessage(_ context.Context, _ domain.TaskID, m domain.MessageData) (task.Outcome, error) {
	d.kept = append(d.kept, m)
	return task.Outcome{}, nil
}

func (d *desk) List(context.Context, domain.TaskID) ([]domain.Ask, error) {
	return slices.Clone(d.asks), nil
}

func (d *desk) Claim(ctx context.Context, id domain.TaskID, ask int64) (domain.Ask, error) {
	return d.Deliver(ctx, id, ask, domain.AnswerDelivered, "")
}

func (d *desk) Deliver(_ context.Context, _ domain.TaskID, ask int64, how domain.AnswerDelivery, why string) (domain.Ask, error) {
	i := slices.IndexFunc(d.asks, func(a domain.Ask) bool { return a.ID == ask })
	d.asks[i].Delivery, d.asks[i].Undelivered = how, why
	return d.asks[i], nil
}

func (d *desk) service() (*Service, *Keyboard) {
	k := &Keyboard{}
	return New(Deps{Tasks: d, Act: d, Lines: d, Peers: d, Asks: d, Messages: d, Echo: d, Keyboard: k}), k
}

func TestALineSaidIsTypedAndKept(t *testing.T) {
	d := &desk{state: domain.Running}
	s, _ := d.service()
	held, err := s.Say(context.Background(), "7", "Mia", "add a test")
	if err != nil || held || !slices.Equal(d.typed, []string{"add a test"}) || len(d.kept) != 1 || d.kept[0].By != "Mia" {
		t.Errorf("held %v, err %v, typed %q, kept %+v", held, err, d.typed, d.kept)
	}
}

func TestALineForAnotherReplicaIsKeptThereAndNotHere(t *testing.T) {
	d := &desk{state: domain.Running, far: "http://two"}
	s, _ := d.service()
	if _, err := s.Say(context.Background(), "7", "Mia", "add a test"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(d.said, []string{"http://two Mia: add a test"}) || len(d.typed) != 0 || len(d.kept) != 0 {
		t.Errorf("said %q, typed %q, kept %+v", d.said, d.typed, d.kept)
	}
}

func TestALineIsRefusedWhileAnotherPersonHoldsTheKeyboard(t *testing.T) {
	for _, state := range []domain.State{domain.Running, domain.Queued} {
		d := &desk{state: state}
		s, k := d.service()
		k.Join("7", "lee", "Lee", true)
		say := func(by domain.Person) error {
			if s.Road(context.Background(), domain.Task{State: state}) == domain.LineHeld {
				return s.Hold(context.Background(), "7", by, "add a test")
			}
			_, err := s.Say(context.Background(), "7", by, "add a test")
			return err
		}
		var seat SeatHeld
		if err := say("mia"); !errors.As(err, &seat) || seat != "Lee" || len(d.kept) != 0 {
			t.Errorf("%s: err %v, kept %+v", state, err, d.kept)
		}
		if err := say("lee"); err != nil || len(d.kept) != 1 {
			t.Errorf("%s: the holder's own line: err %v, kept %+v", state, err, d.kept)
		}
	}
}

func TestAnswersWaitForTheKeyboardAndGoInTheOrderGiven(t *testing.T) {
	at := time.Unix(0, 0)
	d := &desk{state: domain.Waiting, asks: []domain.Ask{
		{ID: 1, Task: "7", Answered: true, Answer: "howdy", AnsweredAt: at.Add(time.Minute), Delivery: domain.AnswerDue},
		{ID: 2, Task: "7", Answered: true, Answer: "8080", AnsweredAt: at, Delivery: domain.AnswerDue},
	}}
	s, k := d.service()
	lee := k.Join("7", "lee", "Lee", true)
	got, err := s.DeliverInTurn(context.Background(), d.asks[0], "mia")
	if err != nil || got.Delivery != domain.AnswerDue || got.Undelivered != "Reply saved. It is typed when Lee lets go of the keyboard." || len(d.typed) != 0 {
		t.Fatalf("while Lee types: %+v, err %v, typed %q", got, err, d.typed)
	}
	s.Leave(context.Background(), "7", lee)
	if want := []string{"moor answer to ask 2: 8080", "moor answer to ask 1: howdy"}; !slices.Equal(d.typed, want) || len(d.kept) != 0 {
		t.Errorf("typed %q, want %q; kept %+v", d.typed, want, d.kept)
	}
}

// A line typed in moor is posted to its task's thread once, at typing time, under its own line id. An ask's answer, and a
// line another replica types, are not posted here.
func TestOnlyALineTypedHereIsPostedToTheThread(t *testing.T) {
	d := &desk{state: domain.Running, asks: []domain.Ask{{ID: 2, Task: "7", Answered: true, Answer: "8080", Delivery: domain.AnswerDue}}}
	s, _ := d.service()
	if _, err := s.Say(context.Background(), "7", "Mia", "add a test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Say(context.Background(), "7", "Mia", "add a test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Deliver(context.Background(), d.asks[0], "mia"); err != nil {
		t.Fatal(err)
	}
	far := &desk{state: domain.Running, far: "http://two"}
	fs, _ := far.service()
	if _, err := fs.Say(context.Background(), "7", "Mia", "add a test"); err != nil {
		t.Fatal(err)
	}
	t.Logf("posted to the thread: %q", d.echoed)
	if len(d.echoed) != 2 || len(far.echoed) != 0 || d.echoed[0] == d.echoed[1] || !strings.HasSuffix(d.echoed[0], " Mia: add a test") || !strings.HasPrefix(d.echoed[0], "line-") {
		t.Errorf("echoed here %q, there %q, want each line typed here once under its own id, and no ask's answer", d.echoed, far.echoed)
	}
}
