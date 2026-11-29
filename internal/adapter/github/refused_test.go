package github_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheCommentEndsAResultWithTheRefusedHostsAndALinkToTheRunPage(t *testing.T) {
	r := newRig(t)
	d := domain.Delivery{Ref: "example-org/shop-web#90", Sections: map[domain.SpecName]domain.Section{
		"PR evidence": {
			Task: "7", Rev: "5f0e2b19c4d7", Version: 1, Line: "Five of five flows passed.", URL: "https://portal.example.test/results/7/1",
			Refused: []string{"host-a.example.com", "host-b.example.com", "host-c.example.com:8080"}, RefusedMore: 4, RunURL: "https://portal.example.test/tasks/7",
		},
		"Dependency check": {Task: "8", Rev: "5f0e2b19c4d7", Line: "No outdated packages.", Refused: []string{"only.example.com"}},
	}}
	want := "<!-- moor:answer example-org/shop-web#90 -->\n" +
		"\n<!-- moor:section spec=Dependency+check rev=5f0e2b19c4d7 -->\n**Dependency check** at `5f0e2b1`: No outdated packages.\n" +
		"Refused by the network policy: `only.example.com`.\n" +
		"\n<!-- moor:section spec=PR+evidence rev=5f0e2b19c4d7 -->\n**PR evidence** at `5f0e2b1`: Five of five flows passed.\n" +
		"[Result page](https://portal.example.test/results/7/1)\n" +
		"Refused by the network policy: `host-a.example.com`, `host-b.example.com`, `host-c.example.com:8080` and 4 more. See the [run page](https://portal.example.test/tasks/7).\n"
	if got := r.adapter.Body(d); got != want {
		t.Errorf("the comment is\n%s\nwant\n%s", got, want)
	}
}

func TestAFailedTaskIsOneLineWithItsReasonAndTheRunPageLink(t *testing.T) {
	r := newRig(t)
	section := func(s domain.Section) string {
		s.Task, s.Rev = "7", "5f0e2b19c4d7"
		return r.adapter.Body(domain.Delivery{Ref: "example-org/shop-web#90", Sections: map[domain.SpecName]domain.Section{"PR evidence": s}})
	}
	head := "<!-- moor:answer example-org/shop-web#90 -->\n\n<!-- moor:section spec=PR+evidence rev=5f0e2b19c4d7 -->\n"
	for name, tt := range map[string]struct {
		in   domain.Section
		want string
	}{
		"after the agent started, with refused hosts": {
			in:   domain.Section{Failure: "time limit reached", Refused: []string{"a.example.com", "b.example.com"}, RunURL: "https://portal.example.test/tasks/7"},
			want: head + "**PR evidence** at `5f0e2b1` failed: time limit reached\nRefused by the network policy: `a.example.com`, `b.example.com`. See the [run page](https://portal.example.test/tasks/7).\n",
		},
		"after the agent started, with none refused": {
			in:   domain.Section{Failure: "time limit reached", RunURL: "https://portal.example.test/tasks/7"},
			want: head + "**PR evidence** at `5f0e2b1` failed: time limit reached\n[Run page](https://portal.example.test/tasks/7)\n",
		},
		"before the agent started": {
			in:   domain.Section{Failure: "no machine could start the box"},
			want: head + "**PR evidence** at `5f0e2b1` failed: no machine could start the box\n",
		},
	} {
		if got := section(tt.in); got != tt.want {
			t.Errorf("%s: the comment is\n%s\nwant\n%s", name, got, tt.want)
		}
	}
}
