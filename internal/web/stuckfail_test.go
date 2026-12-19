package web

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestATaskNobodyAnsweredAtItsPromptNamesTheAgentPartWhicheverPartWasCurrent(t *testing.T) {
	tk := domain.Task{ID: "41", State: domain.Failed, Failure: domain.StuckFailure("Overwrite package-lock.json?")}
	for _, ended := range []string{"", partSetup, partAgent, partReview, partAnswer} {
		v := failOf(tk, &timeline{endedIn: ended})
		if v.Key != partAgent || v.Part != "Agent" {
			t.Errorf("ended in %q: key %q, part %q", ended, v.Key, v.Part)
		}
	}
	html := renderText(t, failBox(runView{Row: rowView{ID: "41"}, Fail: failOf(tk, &timeline{endedIn: partAnswer})}))
	if !strings.Contains(html, ">View in Agent</a>") || !strings.Contains(html, "Reason from the Agent part") {
		t.Errorf("the notice does not lead to the Agent part: %s", html)
	}
}

func TestATaskNobodyAnsweredAtItsPromptNamesWhatNobodyWatchedAndFoldsOnlyTheScreen(t *testing.T) {
	tk := domain.Task{
		ID: "41", State: domain.Failed, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"},
		Failure: domain.StuckFailure("Overwrite package-lock.json?\n❯ Yes, overwrite"),
	}
	v := failOf(tk, &timeline{})
	if v.Line != "Nobody answered a terminal prompt" || v.Screen != "Overwrite package-lock.json?\n❯ Yes, overwrite" {
		t.Fatalf("fail %+v", v)
	}
	if v.Next != "No person started this task, and nobody was watching shop-web. Re-run it to answer the prompt yourself, or watch the repository to be told next time." {
		t.Errorf("next %q", v.Next)
	}
	tk.Spec = &domain.Spec{Name: "Dependency check"}
	if got := failOf(tk, &timeline{}).Next; !strings.Contains(got, "nobody was watching shop-web or Dependency check.") {
		t.Errorf("next of a saved task's run %q", got)
	}
	html := renderText(t, failBox(runView{Fail: v}))
	if !strings.Contains(html, `<pre class="os-conversation-notice-detail">Overwrite package-lock.json?`) || strings.Contains(html, "nobody answered a terminal prompt") {
		t.Errorf("the reason is not the screen alone: %s", html)
	}
}
