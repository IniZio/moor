package domain

import (
	"strings"
	"testing"
)

func TestMentionsAppReadsOnlyWhatAPersonWroteToIt(t *testing.T) {
	t.Parallel()
	fence := strings.Repeat("`", 3)
	cases := []struct {
		name, text string
		want       bool
	}{
		{"a plain mention", "@moor-app add a test", true},
		{"a mention after words", "thanks, @moor-app please add a test", true},
		{"a mention in another case", "@Moor-App go", true},
		{"a mention at the end", "please look @moor-app", true},
		{"a mention before punctuation", "@moor-app, go. Or (@moor-app) go: @moor-app?", true},
		{"a mention at the end of a sentence", "thanks @moor-app.", true},
		{"a mention before a comma", "hi @moor-app, add a test", true},
		{"a mention by the bot's login", "@moor-app[bot] go", true},
		{"a mention on a later line", "Thanks.\n\n@moor-app please", true},
		{"a mention with windows line ends", "Thanks.\r\n@moor-app please\r\n", true},
		{"a mention in a quote line", "> @moor-app please add a test", false},
		{"a mention in a nested quote", ">> @moor-app please", false},
		{"a mention in a quote indented three spaces", "   > @moor-app please", false},
		{"a mention in a quote that ends, then a new one", "> @moor-app said so\n\n@moor-app do it", true},
		{"a mention in a fenced block", "Run:\n" + fence + "\n@moor-app go\n" + fence + "\ndone", false},
		{"a mention in a fenced block with a language", fence + "sh\n@moor-app go\n" + fence, false},
		{"a mention in a tilde fence", "~~~\n@moor-app go\n~~~", false},
		{"a mention after a fenced block", fence + "\nx\n" + fence + "\n@moor-app go", true},
		{"a mention in a fence that is never closed", fence + "\n@moor-app go", false},
		{"a mention in a fence a shorter fence does not close", "~~~~\n~~~\n@moor-app go\n~~~~\n", false},
		{"a mention in inline code", "run `@moor-app go` now", false},
		{"a mention in double backtick code", "run ``@moor-app go`` now", false},
		{"a mention beside inline code", "`x` @moor-app go", true},
		{"a mention after inline code on the same line", "run `make` then @moor-app go", true},
		{"a backtick that opens no code", "it`s fine @moor-app go", true},
		{"a mention in a three backtick span on one line", fence + "@moor-app" + fence, false},
		{"another name that starts with the bot's", "@moor-apps go", false},
		{"another name with a hyphen after", "@moor-app-team go", false},
		{"another name with digits after", "@moor-app2 go", false},
		{"another name with an underscore after", "@moor-app_x go", false},
		{"a team of that name", "@moor-app/reviewers go", false},
		{"a name the bot's is the end of", "@not-moor-app go", false},
		{"an email address", "mail ana@moor-app.example", false},
		{"nothing", "", false},
		{"an at sign alone", "@ look", false},
		{"no mention", "please add a test", false},
		{"a quoted mention and a mention in code", "> @moor-app a\n`@moor-app`", false},
	}
	for _, c := range cases {
		if got := MentionsApp(c.text, "moor-app"); got != c.want {
			t.Errorf("%s: MentionsApp(%q) = %v, want %v", c.name, c.text, got, c.want)
		}
	}
	if MentionsApp("@moor-app go", "") {
		t.Error("an empty name is mentioned by nothing")
	}
}

func TestACommentWakesATaskOnlyWhenAWriterAddressesTheBotAnew(t *testing.T) {
	t.Parallel()
	repo := Repo{Host: DefaultRepoHost, Path: "example-org/shop-web"}
	heard := PullComment{Repo: repo, Pull: 90, ID: 7, Action: CommentCreated, Author: "kai", Text: "@moor-app go", Mentions: true, CanWrite: true}
	cases := []struct {
		name      string
		change    func(*PullComment)
		want      string
		addressed bool
	}{
		{"a writer's new mention", func(*PullComment) {}, "", true},
		{"an edit", func(c *PullComment) { c.Action = CommentEdited }, "ignored: a comment that was edited", false},
		{"a delete", func(c *PullComment) { c.Action = CommentDeleted }, "ignored: a comment that was deleted", false},
		{"a bot", func(c *PullComment) { c.Bot = true }, "ignored: a comment by a bot", false},
		{"no mention", func(c *PullComment) { c.Mentions = false }, "ignored: a comment that does not mention the bot", false},
		{"a reader", func(c *PullComment) { c.CanWrite = false }, "ignored: kai cannot write to example-org/shop-web", true},
	}
	for _, c := range cases {
		comment := heard
		c.change(&comment)
		if got := comment.Unheard(); got != c.want {
			t.Errorf("%s: Unheard() = %q, want %q", c.name, got, c.want)
		}
		if got := comment.Addressed(); got != c.addressed {
			t.Errorf("%s: Addressed() = %v", c.name, got)
		}
	}
}

func TestACommentIsKeptOnlyWhenItIsAddressedToTheBotOrChangesOneThatWas(t *testing.T) {
	t.Parallel()
	repo := Repo{Host: DefaultRepoHost, Path: "example-org/shop-web"}
	base := PullComment{Repo: repo, Pull: 90, ID: 7, Action: CommentCreated, Author: "kai", Text: "@moor-app go", Mentions: true, CanWrite: true}
	cases := []struct {
		name   string
		change func(*PullComment)
		want   bool
	}{
		{"a new mention by a writer", func(*PullComment) {}, true},
		{"a new mention by a reader", func(c *PullComment) { c.CanWrite = false }, true},
		{"a new comment with no mention", func(c *PullComment) { c.Mentions = false }, false},
		{"a new mention by a bot", func(c *PullComment) { c.Bot = true }, false},
		{"an edit of a comment that mentioned the bot", func(c *PullComment) { c.Action, c.Mentioned = CommentEdited, true }, true},
		{"an edit that took the mention away", func(c *PullComment) { c.Action, c.Mentioned, c.Mentions = CommentEdited, true, false }, true},
		{"an edit that adds the mention", func(c *PullComment) { c.Action = CommentEdited }, false},
		{"a delete of a comment that mentioned the bot", func(c *PullComment) { c.Action, c.Mentioned = CommentDeleted, true }, true},
		{"a delete of a comment that did not", func(c *PullComment) { c.Action, c.Mentions = CommentDeleted, false }, false},
		{"a bot's edit of a mention", func(c *PullComment) { c.Action, c.Mentioned, c.Bot = CommentEdited, true, true }, false},
	}
	for _, c := range cases {
		comment := base
		c.change(&comment)
		if got := comment.Kept(); got != c.want {
			t.Errorf("%s: Kept() = %v, want %v", c.name, got, c.want)
		}
	}
}
