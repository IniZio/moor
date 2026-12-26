package domain

import "testing"

func TestTheAskOfACommentIsItsTextWithoutTheMention(t *testing.T) {
	for text, want := range map[string]string{
		"@moor-app why does checkout fail?":    "why does checkout fail?",
		"@Moor-App, Regression check, login":   "Regression check, login",
		"@moor-app: look\nat the cart":         "look\nat the cart",
		"please @moor-app add a test":          "please  add a test",
		"@moor-apps is another name":           "@moor-apps is another name",
		"mail moor-app@example.com, @moor-app": "mail moor-app@example.com,",
	} {
		if got := WithoutMention(text, "moor-app"); got != want {
			t.Errorf("WithoutMention(%q) = %q, want %q", text, got, want)
		}
	}
}
