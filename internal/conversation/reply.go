package conversation

import (
	"context"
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

// Threads reads the chat thread a task was started on. A nil Threads leaves every task with no thread.
type Threads interface {
	ThreadOfTask(ctx context.Context, id domain.TaskID) (domain.ThreadKey, string, bool, error)
	Thread(ctx context.Context, k domain.ThreadKey) (domain.Thread, bool, error)
}

// ReplyDeps are what Replies calls. PublicURL is the portal's address, which a reply cut short links.
type ReplyDeps struct {
	Tasks     Tasks
	Rows      Rows
	Messages  Recorder
	Failures  ReplyFailures
	Replier   Replier
	Threads   Threads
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
// outputs published since that mention, and says how it went in a sentence for the agent. In a task that has a chat thread,
// a turn no mention began is answered at the thread's root (see domain.Mentioned.Target). It is a Refusal when nothing was
// posted: no mention to answer, a second reply in one turn of a thread, or a post that failed, which also leaves a row on
// the task.
func (r *Replies) Reply(ctx context.Context, id domain.TaskID, text string) (string, error) {
	t, rows, err := r.rows(ctx, id)
	if err != nil {
		return "", err
	}
	m := domain.MentionedIn(rows)
	if to := m.Target(); to != nil {
		at, err := r.post(ctx, id, mentionTarget(to.MessageData), text, domain.OutputLinks(domain.PublishedSince(rows, to.Seq)))
		return told(at, err, "Posted on "+to.Origin.Surface)
	}
	root, found, err := r.root(ctx, id)
	switch {
	case err != nil:
		return "", err
	case found:
		return r.replyInThread(ctx, id, t, rows, root, text)
	case m.Answer != nil:
		return "Already replied on " + m.Answer.Origin.Surface + ": " + m.Answer.Origin.URL + "\n", nil
	}
	return "", Refusal(NoMention)
}

// told says how a post went, as the reply tool tells the agent: where it landed, or why it did not.
func told(at domain.Posted, err error, where string) (string, error) {
	switch {
	case errors.Is(err, domain.ErrReplyHeld):
		return "", Refusal("Not posted: " + domain.SourceReason(err) + ".")
	case err != nil:
		return "", Refusal("Not posted: " + domain.SourceReason(err) + ". The task page shows it too; try again, or end your turn.")
	}
	said := where + ": " + at.At + "\n"
	if at.Moved != "" {
		said += domain.Sentence(at.Moved) + "\n"
	}
	return said, nil
}

// TurnEnded posts what the turn that just ended still owes the thread, once. Under the newest mention the agent was typed
// and left unanswered, it posts one line that links the outputs the turn published, and, in a task with a chat thread, the
// agent's last words of the turn. In a task with a chat thread, a turn no mention began and no reply answered gets its last
// words and those links at the thread's root. A turn that published nothing and said nothing posts nothing. A failed post
// leaves a row on the task and nothing else.
func (r *Replies) TurnEnded(ctx context.Context, id domain.TaskID) {
	t, rows, err := r.rows(ctx, id)
	if err != nil {
		slog.WarnContext(ctx, "read the rows of a turn", "task", id, "err", err)
		return
	}
	root, found, err := r.root(ctx, id)
	if err != nil {
		slog.WarnContext(ctx, "find the thread of a turn", "task", id, "err", err)
	}
	turn := domain.ReadTurn(id, t.Run, rows, true)
	links := domain.OutputLinks(domain.PublishedSince(rows, turn.Before))
	last := ""
	if found && turn.Reply == nil {
		last = turn.Last
	}
	if last == "" && links == "" {
		return
	}
	tg := threadTarget(root, turn)
	if to := domain.MentionedIn(rows).Typed; to != nil {
		tg = mentionTarget(to.MessageData)
	} else if !found || turn.Reply != nil {
		return
	}
	_, _ = r.post(ctx, id, tg, last, links)
}

// TurnRecorded tells whether out, of the runner's report r, recorded a turn's end just now: a repeat of one recorded
// writes nothing. The holder of the task's machine link hands such a turn to TurnEnded.
func TurnRecorded(r task.Report, out task.Outcome) bool {
	return r.Kind == task.TurnEnded && len(out.Events) > 0
}

// target is where a post goes and what a failure of it calls it. line is the id a failed post's note names, whose
// ReplyKey is the post's claim; quote opens the post.
type target struct {
	to    domain.Origin
	line  string
	who   string
	quote string
}

func mentionTarget(m domain.MessageData) target {
	return target{to: *m.Origin, line: m.ID, who: m.Origin.Account + " on " + m.Origin.Surface}
}

// threadTarget is the root of a thread for the answer of turn, which opens with the line a person typed to begin it.
func threadTarget(root domain.Origin, turn domain.Turn) target {
	tg := target{to: root, line: turn.Line, who: "the thread on " + root.Surface}
	if turn.Typed != nil {
		tg.quote = domain.Quote(*turn.Typed)
	}
	return tg
}

// post posts text and the links after it at tg and keeps it as the agent's row, or gives why it failed. A failure leaves a
// row a person reads, unless an earlier try holds the reply, which left its own. A post over an earlier try that may be in
// the thread already leaves that row too.
func (r *Replies) post(ctx context.Context, id domain.TaskID, tg target, text, links string) (domain.Posted, error) {
	reply := domain.Reply{To: tg.to, Key: domain.ReplyKey(tg.line), Text: text, Links: links, More: r.taskURL(id), Quote: tg.quote}
	at, err := r.d.Replier.Reply(ctx, reply)
	if errors.Is(err, domain.ErrReplyHeld) {
		return domain.Posted{}, &domain.SourceError{Reason: domain.SourceReason(err), Err: err}
	}
	if at.Earlier != "" {
		r.failed(ctx, id, tg, at.Earlier)
	}
	if err != nil {
		slog.WarnContext(ctx, "post a reply", "task", id, "to", tg.to.URL, "err", err)
		why := domain.SourceReason(err)
		r.failed(ctx, id, tg, why)
		return domain.Posted{}, &domain.SourceError{Reason: why, Err: err}
	}
	if _, rerr := r.d.Messages.RecordMessage(context.WithoutCancel(ctx), id, domain.Replied(reply, at)); rerr != nil {
		slog.WarnContext(ctx, "keep a reply", "task", id, "err", rerr)
	}
	return at, nil
}

// failed keeps on the task why a try at the post to tg was not posted.
func (r *Replies) failed(ctx context.Context, id domain.TaskID, tg target, why string) {
	row := "The reply to " + tg.who + " was not posted: " + why
	if _, err := r.d.Failures.ReplyFailed(context.WithoutCancel(ctx), id, tg.line, row); err != nil {
		slog.WarnContext(ctx, "keep a failed reply", "task", id, "err", err)
	}
}

func (r *Replies) taskURL(id domain.TaskID) string {
	if r.d.PublicURL == "" {
		return ""
	}
	return strings.TrimRight(r.d.PublicURL, "/") + "/tasks/" + url.PathEscape(string(id))
}

// rows are the task and its newest rows, enough to hold its mentions since its last reply and the turn that just ended.
func (r *Replies) rows(ctx context.Context, id domain.TaskID) (domain.Task, []domain.EventRow, error) {
	t, err := r.d.Tasks.Load(ctx, id)
	if err != nil {
		return t, nil, fmt.Errorf("load task %s: %w", id, err)
	}
	rows, err := r.d.Rows.EventsAfter(ctx, id, max(0, t.LastSeq-replyTail), replyTail)
	if err != nil {
		return t, nil, fmt.Errorf("read the rows of %s: %w", id, err)
	}
	return t, rows, nil
}
