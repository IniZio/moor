package web

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const replyURL = "https://github.com/example-org/shop-web/pull/58#issuecomment-4420"

func postedReply(line domain.MessageData, url, text string) domain.MessageData {
	return domain.Replied(domain.Reply{To: *line.Origin, Key: domain.ReplyKey(line.ID), Text: text}, domain.Posted{At: url})
}

// The agent's reply says where it went in the pattern the person's line from GitHub uses, small above it, and the name
// opens the reply where the person reads it.
func TestTheAgentsReplyNamesWhereItWentAndOpensItThere(t *testing.T) {
	line := githubLine("4411", "kai", commentURL, "@moor-app cover the empty case")
	th := mentionThread(line, postedReply(line, replyURL, "Covered."))
	if len(th.Items) != 2 {
		t.Fatalf("items = %+v, want the line and its reply", th.Items)
	}
	if got := th.Items[1]; got.Kind != itemAgent || got.By != "moor on GitHub" || got.ByURL != replyURL {
		t.Fatalf("reply = %+v, want the agent's line by moor on GitHub with the posted comment's address", got)
	}
	html := renderOf(t, threadItems(runView{}, th.Items))
	want := `<a href="` + replyURL + `" target="_blank" rel="noopener noreferrer">moor on GitHub</a>`
	if !strings.Contains(html, want) {
		t.Errorf("the reply does not link where it went, want %q in:\n%s", want, html)
	}
}

// An agent's message that was not a reply, such as its own words in the terminal, says nothing of GitHub.
func TestAnAgentLineThatWasNoReplyNamesNoPlace(t *testing.T) {
	th := mentionThread(domain.MessageData{Role: domain.RoleAgent, Text: "Working on it.", ID: "m1"})
	if len(th.Items) != 1 || th.Items[0].By != "" || th.Items[0].ByURL != "" {
		t.Errorf("items = %+v, want one agent line with no place", th.Items)
	}
}

// Two replies in a row are two comments, so each keeps its name and its own link.
func TestTwoRepliesInARowEachLinkTheirOwnComment(t *testing.T) {
	one := githubLine("4411", "kai", commentURL, "one")
	two := githubLine("4412", "kai", "https://github.com/example-org/shop-web/pull/58#issuecomment-4412", "two")
	other := "https://github.com/example-org/shop-web/pull/58#issuecomment-4421"
	th := mentionThread(one, postedReply(one, replyURL, "Done one."), two, postedReply(two, other, "Done two."))
	html := renderOf(t, threadItems(runView{}, th.Items))
	for _, url := range []string{replyURL, other} {
		if !strings.Contains(html, `href="`+url+`"`) {
			t.Errorf("no link to %s in:\n%s", url, html)
		}
	}
}

// A person outside moor is the GitHub account that wrote the line, and a comment whose account GitHub did not give is
// still someone's, never a name that starts with "on".
func TestAMentionFromOutsideMoorNeverShowsAnEmptyName(t *testing.T) {
	for name, account := range map[string]string{"a login": "kai", "no login": ""} {
		th := mentionThread(githubLine("4411", account, commentURL, "@moor-app look"))
		by := th.Items[0].By
		if strings.TrimSpace(by) == "" || strings.HasPrefix(strings.TrimSpace(by), "on ") || !strings.HasSuffix(by, " on GitHub") {
			t.Errorf("%s: the name over the line is %q", name, by)
		}
		if account != "" && by != account+" on GitHub" {
			t.Errorf("%s: the name over the line is %q, want the account's", name, by)
		}
	}
}
