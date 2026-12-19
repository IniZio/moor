package web

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestATaskNobodyAnsweredAtItsPromptSaysToReRunItAndFoldsOnlyTheScreen(t *testing.T) {
	tk := domain.Task{
		ID: "41", State: domain.Failed, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"},
		Failure: domain.StuckFailure("Overwrite package-lock.json?\n❯ Yes, overwrite"),
	}
	v := failOf(tk, &timeline{})
	if v.Line != "Nobody answered a terminal prompt" || v.Screen != "Overwrite package-lock.json?\n❯ Yes, overwrite" {
		t.Fatalf("fail %+v", v)
	}
	if v.Next != "No person started this task, so nobody could be asked to answer. Re-run it to answer the prompt yourself." {
		t.Errorf("next %q", v.Next)
	}
	html := renderText(t, failBox(runView{Fail: v}))
	if !strings.Contains(html, `<pre class="os-conversation-notice-detail">Overwrite package-lock.json?`) || strings.Contains(html, "nobody answered a terminal prompt") {
		t.Errorf("the reason is not the screen alone: %s", html)
	}
}
