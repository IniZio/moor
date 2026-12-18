package web

import (
	"strings"
	"testing"
)

func TestAPersonsRunOfLinesNamesThemOnlyAboveTheFirst(t *testing.T) {
	items := []threadItem{
		{Kind: itemPerson, By: "Mia", Paras: []string{"one"}},
		{Kind: itemPerson, By: "Mia", Paras: []string{"two"}},
		{Kind: itemAgent, Paras: []string{"ok"}},
		{Kind: itemPerson, By: "Mia", Paras: []string{"three"}},
		{Kind: itemPerson, By: "Ana", Paras: []string{"four"}},
	}
	html := renderOf(t, threadItems(runView{}, items))
	if n := strings.Count(html, "os-conversation-author"); n != 3 {
		t.Errorf("%d names, want Mia, Mia after the agent, and Ana:\n%s", n, html)
	}
	if !strings.Contains(html, "Mia</small><div class=\"os-conversation-message\" data-from=\"person\"><p> one</p></div><div class=\"os-conversation-message\" data-from=\"person\"><p> two") {
		t.Errorf("the second line of a run is named:\n%s", html)
	}
}
