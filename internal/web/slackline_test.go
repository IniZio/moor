package web

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const slackURL = "https://example-org.slack.com/archives/C0SHOP/p1766739600000100"

func slackLineOf(name string) domain.MessageData {
	return domain.Said{By: "kai@example.com", Name: name, Text: "fix the login copy", Ref: "C0SHOP/1766739600.000100/1766739600.000100", URL: slackURL}.Line("ev-1")
}

// A line that came from Slack names its writer there and opens the message in a new tab, as a line from GitHub does.
func TestTheNameOverASlackLineOpensTheMessageOnSlackInANewTab(t *testing.T) {
	th := mentionThread(slackLineOf("Kai"))
	if len(th.Items) != 1 || th.Items[0].By != "Kai on Slack" || th.Items[0].ByURL != slackURL {
		t.Fatalf("items = %+v, want one line by Kai on Slack with the message's address", th.Items)
	}
	html := renderOf(t, messageRow(th.Items[0]))
	want := `<a href="` + slackURL + `" target="_blank" rel="noopener noreferrer">Kai on Slack</a>`
	if !strings.Contains(html, want) {
		t.Errorf("the name does not link the message, want %q in:\n%s", want, html)
	}
}

// A Slack account with no name is still someone's, so the line is never nameless.
func TestASlackLineWithNoNameIsSomeoneOnSlack(t *testing.T) {
	th := mentionThread(slackLineOf(""))
	if len(th.Items) != 1 || th.Items[0].By != "Someone on Slack" {
		t.Fatalf("items = %+v, want one line by Someone on Slack", th.Items)
	}
}

// One function names the writer of a line from either place, so a line from Slack and a line from GitHub read alike and
// the page has no branch for either.
func TestALineFromSlackAndALineFromGitHubAreNamedByOneRule(t *testing.T) {
	for name, line := range map[string]domain.MessageData{
		"Slack":  slackLineOf("Kai"),
		"GitHub": githubLine("4411", "Kai", commentURL, "fix the login copy"),
	} {
		th := mentionThread(line)
		if len(th.Items) != 1 || th.Items[0].By != "Kai on "+name || th.Items[0].ByURL != line.Origin.URL {
			t.Errorf("%s: items = %+v, want one line by Kai on %s linking %s", name, th.Items, name, line.Origin.URL)
		}
		if got := line.Writer(); got != "Kai on "+name {
			t.Errorf("%s: Writer = %q, want %q", name, got, "Kai on "+name)
		}
	}
}
