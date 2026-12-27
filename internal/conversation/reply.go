package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// Replier posts a reply on the surface where a mention was written. A reply posted before under the same key is found
// and posted no more. Its error reads as why it failed, for a person.
type Replier interface {
	Reply(ctx context.Context, r domain.Reply) (domain.Posted, error)
}

// Rows reads a task's rows above after, in order.
type Rows interface {
	EventsAfter(ctx context.Context, id domain.TaskID, after int64, limit int) ([]domain.EventRow, error)
}

// ReplyFailures keeps, on the task, why the reply to the mention of line id line was not posted.
type ReplyFailures interface {
	ReplyFailed(ctx context.Context, id domain.TaskID, line, why string) (task.Outcome, error)
}

// ReplyDeps are what Replies calls. PublicURL is the portal's address, which a reply cut short links.
type ReplyDeps struct {
	Tasks     Tasks
	Rows      Rows
	Messages  Recorder
	Failures  ReplyFailures
	Replier   Replier
	PublicURL string
}

// Replies answers people who mentioned the App, where they wrote.
type Replies struct{ d ReplyDeps }

func NewReplies(d ReplyDeps) *Replies { return &Replies{d: d} }

// NoMention refuses a reply on a task that has no mention to answer, and says what to do instead.
const NoMention = "Not posted: no GitHub comment or Slack message to answer. reply answers a person who mentions moor on the pull request this task opened or in the Slack thread it runs for; say anything else in your turn."

// replyTail is how many of a task's newest rows are read for its mentions: more than one turn writes.
const replyTail = 2000

// Reply posts text as the agent's answer under the newest mention typed to it since its last reply, with links to the
// outputs published since that mention, and says how it went in a sentence for the agent. It is a Refusal when nothing
// was posted: no mention to answer, or a post that failed, which also leaves a row on the task.
func (r *Replies) Reply(ctx context.Context, id domain.TaskID, text string) (string, error) {
	rows, err := r.rows(ctx, id)
	if err != nil {
		return "", err
	}
	m := domain.MentionedIn(rows)
	to := m.Target()
	switch {
	case to == nil && m.Answer != nil:
		return "Already replied on " + m.Answer.Origin.Surface + ": " + m.Answer.Origin.URL + "\n", nil
	case to == nil:
		return "", Refusal(NoMention)
	}
	at, err := r.post(ctx, id, to.MessageData, text, domain.OutputLinks(domain.PublishedSince(rows, to.Seq)))
	switch {
	case errors.Is(err, domain.ErrReplyHeld):
		return "", Refusal("Not posted: " + domain.SourceReason(err) + ".")
	case err != nil:
		return "", Refusal("Not posted: " + domain.SourceReason(err) + ". The task page shows it too; try again, or end your turn.")
	}
	said := "Posted on " + to.Origin.Surface + ": " + at.At + "\n"
	if at.Moved != "" {
		said += domain.Sentence(at.Moved) + "\n"
	}
	return said, nil
}

// TurnEnded posts, under the newest mention the agent was typed and left unanswered, one line that links the outputs the turn
// published. A turn that published nothing posts nothing. A failed post leaves a row on the task and nothing else.
func (r *Replies) TurnEnded(ctx context.Context, id domain.TaskID) {
	rows, err := r.rows(ctx, id)
	if err != nil {
		slog.WarnContext(ctx, "read the rows of a turn", "task", id, "err", err)
		return
	}
	to := domain.MentionedIn(rows).Typed
	if to == nil {
		return
	}
	if links := domain.OutputLinks(domain.PublishedSince(rows, previousTurn(rows))); links != "" {
		_, _ = r.post(ctx, id, to.MessageData, "", links)
	}
}

// TurnRecorded tells whether out, of the runner's report r, recorded a turn's end just now: a repeat of one recorded
// writes nothing. The holder of the task's machine link hands such a turn to TurnEnded.
func TurnRecorded(r task.Report, out task.Outcome) bool {
	return r.Kind == task.TurnEnded && len(out.Events) > 0
}

// previousTurn is the seq of the turn note before the newest, 0 when there is none: the turn that just ended is what
// lies after it.
func previousTurn(rows []domain.EventRow) int64 {
	seen := 0
	for i := len(rows) - 1; i >= 0; i-- {
		var n domain.NoteData
		if rows[i].Kind != domain.KindNote || json.Unmarshal(rows[i].Data, &n) != nil {
			continue
		}
		if phase, _ := domain.NotePhase(n.Text); phase == domain.PhaseTurn {
			if seen++; seen == 2 {
				return rows[i].Seq
			}
		}
	}
	return 0
}

// post posts text and the links after it under mention and keeps it as the agent's row, or gives why it failed. A failure
// leaves a row a person reads, unless an earlier try holds the reply, which left its own. A post over an earlier try that
// may be in the thread already leaves that row too.
func (r *Replies) post(ctx context.Context, id domain.TaskID, mention domain.MessageData, text, links string) (domain.Posted, error) {
	reply := domain.Reply{To: *mention.Origin, Key: domain.ReplyKey(mention.ID), Text: text, Links: links, More: r.taskURL(id)}
	at, err := r.d.Replier.Reply(ctx, reply)
	if errors.Is(err, domain.ErrReplyHeld) {
		return domain.Posted{}, &domain.SourceError{Reason: domain.SourceReason(err), Err: err}
	}
	if at.Earlier != "" {
		r.failed(ctx, id, mention, at.Earlier)
	}
	if err != nil {
		slog.WarnContext(ctx, "post a reply", "task", id, "comment", mention.Origin.URL, "err", err)
		why := domain.SourceReason(err)
		r.failed(ctx, id, mention, why)
		return domain.Posted{}, &domain.SourceError{Reason: why, Err: err}
	}
	if _, rerr := r.d.Messages.RecordMessage(context.WithoutCancel(ctx), id, domain.Replied(reply, at)); rerr != nil {
		slog.WarnContext(ctx, "keep a reply", "task", id, "err", rerr)
	}
	return at, nil
}

// failed keeps on the task why a try at the reply to mention was not posted.
func (r *Replies) failed(ctx context.Context, id domain.TaskID, mention domain.MessageData, why string) {
	row := "The reply to " + mention.Origin.Account + " on " + mention.Origin.Surface + " was not posted: " + why
	if _, err := r.d.Failures.ReplyFailed(context.WithoutCancel(ctx), id, mention.ID, row); err != nil {
		slog.WarnContext(ctx, "keep a failed reply", "task", id, "err", err)
	}
}

func (r *Replies) taskURL(id domain.TaskID) string {
	if r.d.PublicURL == "" {
		return ""
	}
	return strings.TrimRight(r.d.PublicURL, "/") + "/tasks/" + url.PathEscape(string(id))
}

// rows are the task's newest rows, enough to hold its mentions since its last reply and the turn that just ended.
func (r *Replies) rows(ctx context.Context, id domain.TaskID) ([]domain.EventRow, error) {
	t, err := r.d.Tasks.Load(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("load task %s: %w", id, err)
	}
	rows, err := r.d.Rows.EventsAfter(ctx, id, max(0, t.LastSeq-replyTail), replyTail)
	if err != nil {
		return nil, fmt.Errorf("read the rows of %s: %w", id, err)
	}
	return rows, nil
}
