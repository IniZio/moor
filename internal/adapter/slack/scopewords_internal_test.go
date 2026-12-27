package slack

import "testing"

// The words of a scope fault for one scope, for several, and for none named.
func TestTheWordsOfAScopeFaultFitTheScopesNamed(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, needed, want string }{
		{"one scope", "chat:write", "the Slack app lacks the chat:write scope, so someone must add it and reinstall the Slack app"},
		{"two scopes", "a:read,b:read", "the Slack app lacks one of these scopes: a:read, b:read, so someone must add one of them and reinstall the Slack app"},
		{"none named", "", "the Slack app lacks a scope it needs, so someone must add it and reinstall the Slack app"},
	}
	for _, c := range cases {
		if got := scopeWords(c.needed); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
