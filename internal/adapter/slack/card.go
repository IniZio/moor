package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

const (
	// titleMax is how many characters of what the starter asked a status line quotes.
	titleMax = 60
	// perRow is how many buttons one row of a pick card holds, and maxButtons how many a card offers: a channel that
	// allows more shows the first ones, and the first word of a mention names any other.
	perRow, maxButtons = 5, 40
	// hintNameChannel is what a card that offers every repository says, since no repository names the channel.
	hintNameChannel = "Or add `slack: #this-channel` to a repository's settings."
	hintFirstWord   = "More repositories: write one's name first, as in \"@moor shop-web fix the login copy\"."
)

// Place is where a thread's cards go: the channel, and the thread's first message in it.
type Place struct{ Channel, Thread string }

// PlaceOf reads a thread's key, as Said.Thread writes it, into where its cards go.
func PlaceOf(thread string) (Place, error) {
	parts := strings.Split(thread, "/")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return Place{}, fmt.Errorf("%q is not a Slack thread key of workspace, channel and first message", thread)
	}
	return Place{Channel: parts[1], Thread: parts[2]}, nil
}

// StatusState is where the task a thread started is, as its status line says.
type StatusState int

const (
	// StatusRunning is the line of a start: whose key it runs on and what it may do.
	StatusRunning StatusState = iota
	StatusDone
	StatusFailed
	// StatusStopped is a task that was cancelled or superseded.
	StatusStopped
)

var endWords = map[StatusState]string{StatusDone: "done", StatusFailed: "failed", StatusStopped: "stopped"}

// Status is the one message a thread keeps of its task. Nothing of the task's pages, files or failures goes in it, since
// everyone in the channel reads it: an end says one word and links to moor for the rest.
type Status struct {
	State StatusState
	Repo  domain.Repo
	// Title is the start of what the starter asked, which is cut to one short line.
	Title   string
	Starter string
	// OwnKey is whether the task runs on the starter's own agent key, and Access what it may do, such as "may read and
	// push", empty when nothing is known of it.
	OwnKey bool
	Access string
	Link   string
}

// Text is the status in Slack's markup, which is also what a notification and a screen reader show.
func (s Status) Text() string {
	parts := []string{"*" + escape(s.Repo.Name()) + "*"}
	if title := oneLine(s.Title); title != "" {
		parts = append(parts, escape(title))
	}
	if word, ended := endWords[s.State]; ended {
		parts = append(parts, word)
	} else {
		if s.OwnKey {
			parts = append(parts, "runs on "+escape(s.Starter)+"'s key")
		}
		if s.Access != "" {
			parts = append(parts, escape(s.Access))
		}
	}
	if s.Link != "" {
		parts = append(parts, "<"+s.Link+"|Open in moor>")
	}
	return strings.Join(parts, " · ")
}

// oneLine is the start of text on one line, cut at a word when it is long.
func oneLine(text string) string {
	line := strings.Join(strings.Fields(text), " ")
	runes := []rune(line)
	if len(runes) <= titleMax {
		return line
	}
	cut := string(runes[:titleMax])
	if i := strings.LastIndex(cut, " "); i > titleMax/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " .,;:") + "…"
}

// Ask is the card of a thread that asks which repository: one button for each of Choices. Every says the choices are all
// the repositories the organisation allows, because no repository names the channel.
type Ask struct {
	Starter string
	Choices []domain.Repo
	Every   bool
}

// Text is the question.
func (a Ask) Text() string { return "Which repository, " + escape(a.Starter) + "?" }

type cardBlock struct {
	Type     string        `json:"type"`
	BlockID  string        `json:"block_id,omitempty"`
	Text     *text         `json:"text,omitempty"`
	Elements []cardElement `json:"elements,omitempty"`
}

type cardElement struct {
	Type     string `json:"type"`
	Text     *text  `json:"text,omitempty"`
	ActionID string `json:"action_id,omitempty"`
	Value    string `json:"value,omitempty"`
}

func section(mrkdwn string) cardBlock {
	return cardBlock{Type: "section", Text: &text{Type: "mrkdwn", Text: mrkdwn}}
}

func hint(mrkdwn string) cardBlock {
	return cardBlock{Type: "context", Elements: []cardElement{{Type: "mrkdwn", Text: &text{Type: "mrkdwn", Text: mrkdwn}}}}
}

func (a Ask) blocks() []cardBlock {
	blocks := []cardBlock{section(a.Text())}
	shown := a.Choices[:min(len(a.Choices), maxButtons)]
	labels := labelsOf(shown)
	for i := 0; i < len(shown); i += perRow {
		row := cardBlock{Type: "actions", BlockID: "pick_" + strconv.Itoa(i/perRow)}
		for j := i; j < min(i+perRow, len(shown)); j++ {
			row.Elements = append(row.Elements, cardElement{
				Type: "button", Text: &text{Type: "plain_text", Text: labels[j]}, ActionID: PickAction + ":" + strconv.Itoa(j), Value: shown[j].String(),
			})
		}
		blocks = append(blocks, row)
	}
	if len(shown) < len(a.Choices) {
		blocks = append(blocks, hint(hintFirstWord))
	}
	if a.Every {
		blocks = append(blocks, hint(hintNameChannel))
	}
	return blocks
}

// labelsOf names each repository by its name, and by owner/name where another of them has the same name.
func labelsOf(repos []domain.Repo) []string {
	count := map[string]int{}
	for _, r := range repos {
		count[r.Name()]++
	}
	labels := make([]string, len(repos))
	for i, r := range repos {
		labels[i] = r.Name()
		if count[r.Name()] > 1 {
			labels[i] = string(r.Path)
		}
	}
	return labels
}

// Poster posts the cards of a thread as the bot whose token Token reads at each call. API is Slack's Web API address,
// ending in a slash.
type Poster struct {
	API   string
	HTTP  *http.Client
	Token func(ctx context.Context) (string, error)
}

// PostAsk posts the pick card in the thread and gives its timestamp, which names the message later.
func (p *Poster) PostAsk(ctx context.Context, at Place, a Ask) (string, error) {
	return p.post(ctx, at, a.Text(), a.blocks())
}

// PostStatus posts the status line in the thread and gives its timestamp.
func (p *Poster) PostStatus(ctx context.Context, at Place, s Status) (string, error) {
	return p.post(ctx, at, s.Text(), []cardBlock{section(s.Text())})
}

// EditStatus makes the message at ts the status s, which drops any buttons it had.
func (p *Poster) EditStatus(ctx context.Context, at Place, ts string, s Status) error {
	blocks, err := json.Marshal([]cardBlock{section(s.Text())})
	if err != nil {
		return fmt.Errorf("encode the status: %w", err)
	}
	return p.call(ctx, "chat.update", url.Values{"channel": {at.Channel}, "ts": {ts}, "text": {s.Text()}, "blocks": {string(blocks)}}, nil)
}

// Whisper sends text to user alone, in the thread. Nobody else in the channel reads it.
func (p *Poster) Whisper(ctx context.Context, at Place, user, note string) error {
	return p.call(ctx, "chat.postEphemeral", url.Values{"channel": {at.Channel}, "user": {user}, "thread_ts": {at.Thread}, "text": {note}}, nil)
}

func (p *Poster) post(ctx context.Context, at Place, line string, blocks []cardBlock) (string, error) {
	raw, err := json.Marshal(blocks)
	if err != nil {
		return "", fmt.Errorf("encode the card: %w", err)
	}
	var out struct {
		TS string `json:"ts"`
	}
	form := url.Values{"channel": {at.Channel}, "thread_ts": {at.Thread}, "text": {line}, "blocks": {string(raw)}}
	if err := p.call(ctx, "chat.postMessage", form, &out); err != nil {
		return "", err
	}
	return out.TS, nil
}

// NotPosted tells whether Slack answered that it did not do what a call asked, as opposed to a call that failed on the
// way, which may have been done.
func NotPosted(err error) bool {
	var api *apiError
	return errors.As(err, &api) && api.refused()
}

// call makes one Web API call, which it never repeats, and gives a failure the reason a person reads on the task.
func (p *Poster) call(ctx context.Context, method string, form url.Values, out any) error {
	token, err := p.Token(ctx)
	if errors.Is(err, domain.ErrNotFound) {
		return failed("the organisation has no secret named slack", fmt.Errorf("the slack bot token: %w", err))
	}
	if err != nil {
		return failed("the secret slack could not be read", fmt.Errorf("the slack bot token: %w", err))
	}
	err = apiClient{p.API, p.HTTP}.call(ctx, token, method, form, out)
	var api *apiError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &api) && api.Code != "":
		return failed("Slack answered "+api.Code, err)
	case errors.As(err, &api):
		return failed("Slack answered HTTP "+strconv.Itoa(api.Status), err)
	}
	return failed("Slack could not be reached", err)
}
