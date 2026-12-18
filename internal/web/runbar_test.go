package web

import "testing"

func TestADraftJoinsTheTopBarFactsInTheSameType(t *testing.T) {
	v := runView{Row: rowView{ID: "7", Draft: "Dependency check"}, Facts: factsView{Harness: "claude", Dur: "4m 01s"}}
	if got, want := barFacts(v), "#7 · claude · 4m 01s · draft of Dependency check"; got != want {
		t.Errorf("facts = %q, want %q", got, want)
	}
}
