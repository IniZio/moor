package domain

import (
	"testing"
	"time"
)

func TestTheThreadShowsTheNewestOpenNamedTaskElseTheOneFinishedLast(t *testing.T) {
	t.Parallel()
	at := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	open := func(n int, title string) NamedTask { return NamedTask{Number: n, Title: title, NamedAt: at} }
	done := func(n int, title string, after time.Duration) NamedTask {
		return NamedTask{Number: n, Title: title, NamedAt: at, DoneAt: at.Add(after), Result: "ok"}
	}
	cases := []struct {
		name string
		all  []NamedTask
		want string
	}{
		{"none", nil, ""},
		{"one open", []NamedTask{open(1, "a")}, "a"},
		{"the newest open", []NamedTask{open(1, "a"), open(2, "b")}, "b"},
		{"an open one beats a newer done one", []NamedTask{open(1, "a"), done(2, "b", time.Hour)}, "a"},
		{"all done, the last finished", []NamedTask{done(1, "a", 2*time.Hour), done(2, "b", time.Hour)}, "a"},
		{"all done at once, the higher number", []NamedTask{done(1, "a", time.Hour), done(2, "b", time.Hour)}, "b"},
	}
	for _, c := range cases {
		got, ok := ShownNamed(c.all)
		if ok != (c.want != "") || got.Title != c.want {
			t.Errorf("%s: %q, %v, want %q", c.name, got.Title, ok, c.want)
		}
	}
}
