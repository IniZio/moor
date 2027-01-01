package github_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestALiveTasksSectionLinksItsScreenAndNamesNoSshEntry(t *testing.T) {
	r := newRig(t)
	watch := "https://portal.example.test/tasks/7/screen"
	for name, s := range map[string]domain.Section{
		"a report": {Task: "7", Rev: "5f0e2b19c4d7", Version: 1, Line: "Done.", Summary: "All five flows passed.", URL: "https://portal.example.test/results/7/1", Watch: watch},
		"a line":   {Task: "7", Rev: "5f0e2b19c4d7", Version: 1, Line: "Done.", URL: "https://portal.example.test/results/7/1", Watch: watch},
	} {
		got := r.adapter.Body(domain.Delivery{Ref: "example-org/shop-web#90", Sections: map[domain.SpecName]domain.Section{"PR evidence": s}})
		if !strings.Contains(got, "[Watch]("+watch+")") {
			t.Errorf("%s: the comment is\n%s\nwant a Watch link to %s", name, got, watch)
		}
		if strings.Contains(strings.ToLower(got), "ssh") {
			t.Errorf("%s: the comment names an ssh entry:\n%s", name, got)
		}
		s.Watch = ""
		got = r.adapter.Body(domain.Delivery{Ref: "example-org/shop-web#90", Sections: map[domain.SpecName]domain.Section{"PR evidence": s}})
		if strings.Contains(got, "Watch") {
			t.Errorf("%s: the comment of an ended task is\n%s\nwant no Watch", name, got)
		}
	}
}

func TestAScreenLinkThatIsNotAWebAddressIsLeftOut(t *testing.T) {
	r := newRig(t)
	s := domain.Section{Task: "7", Rev: "5f0e2b19c4d7", Version: 1, Line: "Done.", Watch: "javascript:alert(1)"}
	got := r.adapter.Body(domain.Delivery{Ref: "example-org/shop-web#90", Sections: map[domain.SpecName]domain.Section{"PR evidence": s}})
	if strings.Contains(got, "Watch") || strings.Contains(got, "javascript") {
		t.Errorf("the comment is\n%s\nwant no Watch link", got)
	}
}
