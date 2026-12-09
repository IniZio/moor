package github_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestASectionEndsWithItsResultPageAndNothingAboutTheNetwork(t *testing.T) {
	r := newRig(t)
	d := domain.Delivery{Ref: "example-org/shop-web#90", Sections: map[domain.SpecName]domain.Section{
		"PR evidence":      {Task: "7", Rev: "5f0e2b19c4d7", Version: 1, Line: "Five of five flows passed.", URL: "https://portal.example.test/results/7/1"},
		"Dependency check": {Task: "8", Rev: "5f0e2b19c4d7", Line: "No outdated packages."},
	}}
	want := "<!-- moor:answer example-org/shop-web#90 -->\n" +
		"\n<!-- moor:section spec=Dependency+check rev=5f0e2b19c4d7 -->\n**Dependency check** at `5f0e2b1`: No outdated packages.\n" +
		"\n<!-- moor:section spec=PR+evidence rev=5f0e2b19c4d7 -->\n**PR evidence** at `5f0e2b1`: Five of five flows passed.\n" +
		"[Result page](https://portal.example.test/results/7/1)\n"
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
		"after the agent started": {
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
