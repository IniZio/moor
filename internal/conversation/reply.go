package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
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
// outputs published since that mention, and says how it went in a sentence for the agent. In a task started on a chat
// thread, text with no mention to answer goes to the thread's root (see replyAtRoot). It is a Refusal when nothing was
// posted: no mention to answer, or a post that failed, which also leaves a row on the task.
func (r *Replies) Reply(ctx context.Context, id domain.TaskID, text string) (string, error) {
	rows, err := r.rows(ctx, id)
	if err != nil {
		return "", err
	}
	m := domain.MentionedIn(rows)
	if to := m.Target(); to != nil {
		tg := mentionTarget(to.MessageData)
		at, err := r.post(ctx, id, tg, r.compose(id, tg, text, "", domain.OutputLinks(domain.PublishedSince(rows, to.Seq))))
		return told(at, err, "Posted on "+to.Origin.Surface)
	}
	root, found, err := r.root(ctx, id)
	switch {
	case err != nil:
		return "", err
	case found:
		return r.replyAtRoot(ctx, id, rows, root, text)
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

// TurnEnded posts what the turn that the turn note at seq end closed still owes. In a task started on a chat thread, it
// posts at the thread's root each answer of the agent's log since the turn note before the last two (see domain.Answers)
// that is not posted yet, in the log's order, each under the claim of its own message: a note that comes late, again,
// on another replica or over two turns posts each answer once. The last one carries the links to the outputs the turn
// published. Under the newest mention the agent was typed and left unanswered, outside that thread or with no answer
// to carry them, it posts only those links. A failed post leaves a row on the task and nothing else.
func (r *Replies) TurnEnded(ctx context.Context, id domain.TaskID, end int64) {
	rows, err := r.rows(ctx, id)
	if err != nil {
		slog.WarnContext(ctx, "read the rows of a turn", "task", id, "err", err)
		return
	}
	prev := turnBefore(rows, end)
	links := domain.OutputLinks(domain.PublishedSince(rows, prev))
	root, inThread, err := r.root(ctx, id)
	logIf(ctx, err, "find the thread of a turn", id)
	var answers []domain.Answer
	if inThread {
		answers = domain.Answers(rows, turnBefore(rows, prev), end)
	}
	if to := domain.MentionedIn(rows).Typed; to != nil && (len(answers) == 0 || !domain.ChatSurface(to.Origin.Surface)) {
		tg := mentionTarget(to.MessageData)
		r.postOwed(ctx, id, tg, r.compose(id, tg, "", "", links))
		links = ""
	}
	for i, a := range answers {
		tg := target{to: root, line: endLine(id, a.ID), who: "the thread on " + root.Surface}
		withLinks := ""
		if i == len(answers)-1 {
			withLinks = links
		}
		r.postOwed(ctx, id, tg, r.compose(id, tg, "", a.Text, withLinks))
	}
}

// postOwed posts what a turn's end owes, when it holds anything.
func (r *Replies) postOwed(ctx context.Context, id domain.TaskID, tg target, rep domain.Reply) {
	if rep.Full() != "" {
		_, _ = r.post(ctx, id, tg, rep)
	}
}

func logIf(ctx context.Context, err error, what string, id domain.TaskID) {
	if err != nil {
		slog.WarnContext(ctx, what, "task", id, "err", err)
	}
}

// TurnRecorded is the seq of the turn note that out, of the runner's report r, recorded just now, and false when it
// recorded none: a repeat of one recorded writes nothing. The holder of the task's machine link hands such a turn to
// TurnEnded.
func TurnRecorded(r task.Report, out task.Outcome) (int64, bool) {
	if r.Kind != task.TurnEnded {
		return 0, false
	}
	end := turnBefore(out.Events, math.MaxInt64)
	return end, end > 0
}

// turnBefore is the seq of the newest turn note of rows below seq before, 0 when there is none.
func turnBefore(rows []domain.EventRow, before int64) int64 {
	for i := len(rows) - 1; i >= 0; i-- {
		var n domain.NoteData
		if rows[i].Seq >= before || rows[i].Kind != domain.KindNote || json.Unmarshal(rows[i].Data, &n) != nil {
			continue
		}
		if phase, _ := domain.NotePhase(n.Text); phase == domain.PhaseTurn {
			return rows[i].Seq
		}
	}
	return 0
}

// target is where a post goes and what a failure of it calls it. line is the id a failed post's note names, whose
// ReplyKey is the post's claim.
type target struct {
	to   domain.Origin
	line string
	who  string
}

func mentionTarget(m domain.MessageData) target {
	return target{to: *m.Origin, line: m.ID, who: m.Origin.Account + " on " + m.Origin.Surface}
}

// compose is the post at tg of text the agent passed to the reply tool, or of words it did not pass, then links. The
// words it did not pass reach the post only as domain.UnaskedAt lets them: at a chat thread, and nowhere else.
func (r *Replies) compose(id domain.TaskID, tg target, text, unasked, links string) domain.Reply {
	return domain.Reply{To: tg.to, Key: domain.ReplyKey(tg.line), Text: text, Links: links, More: r.taskURL(id), Unasked: domain.UnaskedAt(tg.to, unasked)}
}

// post posts reply at tg and keeps it as the agent's row, or gives why it failed. A failure leaves a row a person reads,
// unless an earlier try holds the reply, which left its own. A post over an earlier try that may be in the thread already
// leaves that row too. A reply an earlier try posted is not kept again.
func (r *Replies) post(ctx context.Context, id domain.TaskID, tg target, reply domain.Reply) (domain.Posted, error) {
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
	if at.Before {
		return at, nil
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
