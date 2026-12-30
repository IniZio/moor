package storetest

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// KeptStore keeps the proposals of tasks that a Try measures, apart from the asks.
type KeptStore interface {
	// KeepProposal keeps p once for its task and key, and gives the one kept, with whether this call kept it. A repeated
	// call keeps nothing and gives the first proposal back.
	KeepProposal(ctx context.Context, p domain.KeptProposal) (domain.KeptProposal, bool, error)
	// KeptProposals lists the proposals kept for the task, the first kept first.
	KeptProposals(ctx context.Context, task domain.TaskID) ([]domain.KeptProposal, error)
}

// KeptSubject is one empty store of kept proposals, and a way to make the task that a database requires one to name.
type KeptSubject struct {
	Store KeptStore
	Task  func(t *testing.T, id domain.TaskID)
}

// RunKept runs every kept proposal case on a fresh subject.
func RunKept(t *testing.T, fresh func(t *testing.T) KeptSubject) {
	t.Helper()
	cases := []struct {
		name string
		run  func(*testing.T, KeptSubject)
	}{
		{"a task nobody kept a proposal for lists none", keptNone},
		{"a change of the home reads back with its files", keptFiles},
		{"a proposed text reads back with the version it changes", keptSpec},
		{"a repeated key keeps one and gives the first back", keptRepeat},
		{"the same key of two tasks is two proposals", keptApart},
		{"a task lists its proposals in the order kept", keptOrder},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := fresh(t)
			s.Task(t, "t1")
			s.Task(t, "t2")
			c.run(t, s)
		})
	}
}

func keep(t *testing.T, s KeptStore, p domain.KeptProposal) (domain.KeptProposal, bool) {
	t.Helper()
	got, added, err := s.KeepProposal(context.Background(), p)
	if err != nil {
		t.Fatalf("keep %s of %s: %v", p.Key, p.Task, err)
	}
	return got, added
}

func kept(t *testing.T, s KeptStore, id domain.TaskID) []domain.KeptProposal {
	t.Helper()
	got, err := s.KeptProposals(context.Background(), id)
	if err != nil {
		t.Fatalf("list the proposals kept for %s: %v", id, err)
	}
	return got
}

func keptNone(t *testing.T, s KeptSubject) {
	if got := kept(t, s.Store, "t1"); len(got) != 0 {
		t.Fatalf("kept %+v, want none", got)
	}
}

func keptFiles(t *testing.T, s KeptSubject) {
	want := domain.KeptProposal{Task: "t1", Key: "k1", Text: "Run the check at seven\n\nIt overlaps the backup.", Files: []domain.ProposedFile{{Path: "tasks/check.yaml", Text: "prompt: x\n"}, {Path: "skills/a/SKILL.md", Text: "# a\n"}}}
	got, added := keep(t, s.Store, want)
	if !added || got.ID == 0 || got.Created.IsZero() {
		t.Fatalf("kept %+v (added %v), want a new row with an id and a time", got, added)
	}
	list := kept(t, s.Store, "t1")
	if len(list) != 1 || !reflect.DeepEqual(clean(list[0]), want) || list[0].Spec != nil {
		t.Fatalf("listed %+v, want %+v alone", list, want)
	}
}

func keptSpec(t *testing.T, s KeptSubject) {
	for _, file := range []string{"", "tasks/saved/check.yaml"} {
		want := domain.KeptProposal{Task: "t1", Key: "k-" + file, Text: "allow pypi", Spec: &domain.SpecChange{File: file, Base: 3, Text: "prompt: y\n"}}
		keep(t, s.Store, want)
		var got *domain.KeptProposal
		for _, p := range kept(t, s.Store, "t1") {
			if p.Key == want.Key {
				got = &p
			}
		}
		if got == nil || !reflect.DeepEqual(clean(*got), want) || got.Files != nil {
			t.Errorf("file %q: listed %+v, want %+v", file, got, want)
		}
	}
}

func keptRepeat(t *testing.T, s KeptSubject) {
	first, added := keep(t, s.Store, domain.KeptProposal{Task: "t1", Key: "k1", Text: "first", Files: []domain.ProposedFile{{Path: "a", Text: "1"}}})
	again, addedAgain := keep(t, s.Store, domain.KeptProposal{Task: "t1", Key: "k1", Text: "second", Files: []domain.ProposedFile{{Path: "b", Text: "2"}}})
	if !added || addedAgain {
		t.Errorf("added %v then %v, want true then false", added, addedAgain)
	}
	if !reflect.DeepEqual(again, first) {
		t.Errorf("the repeated call gave %+v, want the first, %+v", again, first)
	}
	if list := kept(t, s.Store, "t1"); len(list) != 1 || !reflect.DeepEqual(list[0], first) {
		t.Errorf("listed %+v, want the first alone", list)
	}
}

func keptApart(t *testing.T, s KeptSubject) {
	keep(t, s.Store, domain.KeptProposal{Task: "t1", Key: "k1", Text: "one", Files: []domain.ProposedFile{{Path: "a", Text: "1"}}})
	if _, added := keep(t, s.Store, domain.KeptProposal{Task: "t2", Key: "k1", Text: "two", Files: []domain.ProposedFile{{Path: "a", Text: "2"}}}); !added {
		t.Error("the key of another task kept nothing")
	}
	if one, two := kept(t, s.Store, "t1"), kept(t, s.Store, "t2"); len(one) != 1 || one[0].Text != "one" || len(two) != 1 || two[0].Text != "two" {
		t.Errorf("t1 holds %+v and t2 holds %+v", one, two)
	}
}

func keptOrder(t *testing.T, s KeptSubject) {
	for _, k := range []string{"k3", "k1", "k2"} {
		keep(t, s.Store, domain.KeptProposal{Task: "t1", Key: k, Text: k, Files: []domain.ProposedFile{{Path: "a", Text: k}}})
	}
	var keys []string
	for _, p := range kept(t, s.Store, "t1") {
		keys = append(keys, p.Key)
	}
	if want := []string{"k3", "k1", "k2"}; !reflect.DeepEqual(keys, want) {
		t.Errorf("listed %v, want %v", keys, want)
	}
}

// clean is p without the id and the time, which a case cannot set.
func clean(p domain.KeptProposal) domain.KeptProposal {
	p.ID, p.Created = 0, time.Time{}
	return p
}
