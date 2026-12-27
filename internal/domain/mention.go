package domain

import (
	"regexp"
	"strconv"
	"strings"
)

// CommentAction is what happened to a comment, in the source's own words: created, edited or deleted.
type CommentAction string

const (
	CommentCreated CommentAction = "created"
	CommentEdited  CommentAction = "edited"
	CommentDeleted CommentAction = "deleted"
)

// Comment is a comment on a pull request or on an issue, as its source delivered it and its adapter read it. Number
// and ID are the source's own numbers: the pull request's or issue's, and the comment's. OnIssue is true for a comment on a
// plain issue, and OnLine for one on a line of a pull request's diff; a comment in a pull request's conversation is
// neither. AuthorID is the source's number for the author, which stays when a login changes. Bot is true when the author
// is a bot account, the App itself included. Mentions is true when the text names the App outside a quote and outside
// code. CanWrite says whether the author may write to the repository, and is read only for a comment that is Addressed.
type Comment struct {
	Repo     Repo
	Number   int
	OnIssue  bool
	OnLine   bool
	ID       int64
	AuthorID int64
	Action   CommentAction
	Author   string
	Bot      bool
	Text     string
	URL      string
	Mentions bool
	// Mentioned is true when the comment named the App before this delivery: in the text an edit replaced, or in a deleted
	// comment's text. It is false for a new comment.
	Mentioned bool
	CanWrite  bool
	// Ask is the text with the mentions of the App taken out: what the comment asks of it.
	Ask string
	// Surface is the source as a person names it, such as GitHub.
	Surface string
}

// Heard is the comment as a person's line, named by the source and comment id so a redelivery is the same line.
func (c Comment) Heard(source EventSource) MessageData {
	ref := strconv.FormatInt(c.ID, 10)
	return MessageData{
		Role: RolePerson, Text: c.Text, Source: SourceTyped, ID: string(source) + "-comment-" + ref,
		Origin: &Origin{Surface: c.Surface, Account: c.Author, Ref: ref, URL: c.URL},
	}
}

// UnroutedMention is the outcome older replicas stored for a mention they passed to no task.
const UnroutedMention = "noted: a mention of the bot, not passed to a task yet"

// Addressed is true for a new comment, by a person, that names the App: the only kind that can reach a task, once its
// author is known to write to the repository.
func (c Comment) Addressed() bool {
	return c.Action == CommentCreated && !c.Bot && c.Mentions
}

// Kept is true for a comment that moor stores a delivery for: one that is Addressed, and an edit or a delete, by a person, of
// a comment that named the App. Every other comment leaves no row and no text.
func (c Comment) Kept() bool {
	return c.Addressed() || (c.Action != CommentCreated && !c.Bot && c.Mentioned)
}

// Unheard is why the comment reaches no task, in the words a delivery's outcome is stored with, or empty when it does.
func (c Comment) Unheard() string {
	switch c.heard() {
	case StartNotNew:
		return "ignored: a comment that was " + string(c.Action)
	case StartByBot:
		return "ignored: a comment by a bot"
	case StartNoMention:
		return "ignored: a comment that does not mention the bot"
	case StartCannotWrite:
		return "ignored: " + c.Author + " cannot write to " + string(c.Repo.Path)
	case StartMay, StartGone, StartNotConnected, StartNotAsker, StartNotWaiting:
	}
	return ""
}

var (
	fenceLine = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
	quoteLine = regexp.MustCompile(`^ {0,3}>`)
)

// MentionsApp tells whether text names the App by its slug with an @, as a person writing to it would: outside a quoted
// reply, a fenced block and inline code, and not as the start of another name, a team, or an email address. It ignores case.
func MentionsApp(text, slug string) bool {
	if slug == "" {
		return false
	}
	name := appName(slug)
	var s scanner
	for _, line := range strings.Split(text, "\n") {
		if s.prose(strings.TrimSuffix(line, "\r")) && name.MatchString(withoutCode(line)) {
			return true
		}
	}
	return false
}

// appName matches a mention of the App by its slug, with the character before it and the one after as groups.
func appName(slug string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_])@` + regexp.QuoteMeta(slug) + `($|[^A-Za-z0-9_/-])`)
}

// WithoutMention is text with each mention of the App by slug taken out, and the spaces and the comma or colon that
// parted the first from the rest: "@moor-app, why does it fail?" asks "why does it fail?".
func WithoutMention(text, slug string) string {
	if slug == "" {
		return strings.TrimSpace(text)
	}
	return strings.TrimLeft(strings.TrimSpace(appName(slug).ReplaceAllString(text, "$1$2")), " \t\r\n,:;")
}

// scanner walks a comment line by line, remembering the fenced block it is in: the marker that closes it, or empty.
type scanner struct{ fence string }

// prose says whether the line is prose: neither in a fenced block, nor a fence, nor a quoted line.
func (s *scanner) prose(line string) bool {
	if s.fence != "" {
		if closesFence(line, s.fence) {
			s.fence = ""
		}
		return false
	}
	if s.fence = opensFence(line); s.fence != "" {
		return false
	}
	return !quoteLine.MatchString(line)
}

// opensFence gives the marker a line opens a fenced block with, or empty. A backtick fence takes no backtick in its info
// string, so a line of three backticks, text and three backticks is inline code.
func opensFence(line string) string {
	m := fenceLine.FindStringSubmatch(line)
	if m == nil || (m[1][0] == '`' && strings.Contains(m[2], "`")) {
		return ""
	}
	return m[1]
}

// closesFence tells whether the line closes a block opened by fence: a run of the same character at least as long, and nothing else.
func closesFence(line, fence string) bool {
	run := strings.TrimLeft(strings.TrimRight(line, " \t"), " ")
	return len(line)-len(strings.TrimLeft(line, " ")) <= 3 && len(run) >= len(fence) && strings.Trim(run, fence[:1]) == ""
}

// withoutCode blanks the inline code spans of a line: a run of backticks and the next run of the same length close it,
// and a run with no match is plain text.
func withoutCode(line string) string {
	var b strings.Builder
	for i := 0; i < len(line); {
		if line[i] != '`' {
			b.WriteByte(line[i])
			i++
			continue
		}
		n := backtickRun(line[i:])
		end := closingRun(line[i+n:], n)
		if end < 0 {
			b.WriteString(line[i : i+n])
			i += n
			continue
		}
		b.WriteByte(' ')
		i += n + end + n
	}
	return b.String()
}

func backtickRun(s string) int { return len(s) - len(strings.TrimLeft(s, "`")) }

// closingRun finds where in s a run of exactly n backticks starts, or -1.
func closingRun(s string, n int) int {
	for i := 0; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		run := backtickRun(s[i:])
		if run == n {
			return i
		}
		i += run
	}
	return -1
}
