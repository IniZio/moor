package domain

import "strings"

// ChatSurface tells whether surface is a chat whose thread a task runs in, which takes what the agent did not pass to
// the reply tool. Only Slack is one. GitHub is not, as a pull request may be public, and a surface added later is not
// until it is named here.
func ChatSurface(surface string) bool {
	return surface == SurfaceSlack
}

// Unasked is what a post carries that the agent did not pass to the reply tool: the line a person typed in moor, quoted
// above the post, and the agent's last words of its turn. Only UnaskedAt fills it, so no other place gets it.
type Unasked struct {
	quote string
	last  string
}

// UnaskedAt is the line typed and the last words as a post at to may carry them: escaped for a chat thread, so no line
// pings a channel or a person, and empty for any other place.
func UnaskedAt(to Origin, typed *MessageData, last string) Unasked {
	if !ChatSurface(to.Surface) {
		return Unasked{}
	}
	u := Unasked{last: SlackEscape(strings.TrimSpace(last))}
	if typed != nil {
		u.quote = typedQuote(*typed)
	}
	return u
}

// Quote is the line typed, quoted, empty for none.
func (u Unasked) Quote() string { return u.quote }

// Last is the agent's last words of its turn, empty for none.
func (u Unasked) Last() string { return u.last }

// slackEscapes are the characters Slack reads as its own markup in a message's text, as their HTML entities.
var slackEscapes = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// SlackEscape is s with &, < and > as Slack's formatting reference asks for text that is not markup: a <!channel>, a
// <@U123> or a <https://x|link> in s is words, and a > at the start of a line quotes nothing.
func SlackEscape(s string) string { return slackEscapes.Replace(s) }

// quoteMax is the most characters of a typed line that a quote repeats.
const quoteMax = 300

// typedQuote is the line a person typed in moor as a quote that opens the answer to it, with who typed it and where: the
// thread reads whole for people who never saw the portal.
func typedQuote(d MessageData) string {
	text := strings.TrimSpace(d.Text)
	if runes := []rune(text); len(runes) > quoteMax {
		text = string(runes[:quoteMax]) + "…"
	}
	lines := strings.Split(SlackEscape(text), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight("> "+l, " ")
	}
	lines[len(lines)-1] += "  — " + SlackEscape(d.Writer()) + ", typed in moor"
	return strings.Join(lines, "\n")
}
