package web

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// A Slack line whose message has no address shows its writer's name and no link, so the page has no anchor that goes
// nowhere.
func TestTheNameOverASlackLineWithNoAddressIsNotALink(t *testing.T) {
	th := mentionThread(domain.Said{By: "kai@example.com", Name: "Kai", Text: "fix the login copy", Ref: "C0SHOP/1/1"}.Line("ev-1"))
	if len(th.Items) != 1 || th.Items[0].By != "Kai on Slack" || th.Items[0].ByURL != "" {
		t.Fatalf("items = %+v, want one line by Kai on Slack with no address", th.Items)
	}
	html := renderOf(t, messageRow(th.Items[0]))
	if !strings.Contains(html, "Kai on Slack") || strings.Contains(html, "<a ") || strings.Contains(html, "href") {
		t.Errorf("the name of a line with no address, want the name and no link in:\n%s", html)
	}
}
