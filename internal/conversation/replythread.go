package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// root finds the root of the chat thread task id was started on, and says whether it has one: the origin of the thread's
// first line, where the answers of its turns go. A task with no thread, or a thread on GitHub, has none.
func (r *Replies) root(ctx context.Context, id domain.TaskID) (domain.Origin, bool, error) {
	if r.d.Threads == nil {
		return domain.Origin{}, false, nil
	}
	key, _, found, err := r.d.Threads.ThreadOfTask(ctx, id)
	if err != nil {
		return domain.Origin{}, false, fmt.Errorf("find the thread of %s: %w", id, err)
	}
	if !found {
		return domain.Origin{}, false, nil
	}
	th, _, err := r.d.Threads.Thread(ctx, key)
	if err != nil {
		return domain.Origin{}, false, fmt.Errorf("read the thread of %s: %w", id, err)
	}
	if root := th.Root(); root != nil {
		return *root, true, nil
	}
	return domain.Origin{}, false, nil
}

// replyAtRoot posts text at the root of the thread, with links to the outputs published since the newest turn note. Each
// call posts. Its claim is the task, that note and the words, so a call made again with the same words, by a retry or
// another replica, posts them once and is told they are in the thread already.
func (r *Replies) replyAtRoot(ctx context.Context, id domain.TaskID, rows []domain.EventRow, root domain.Origin, text string) (string, error) {
	since := turnBefore(rows, math.MaxInt64)
	tg := target{to: root, line: wordsLine(id, since, text), who: "the thread on " + root.Surface}
	at, err := r.post(ctx, id, tg, r.compose(id, tg, text, "", domain.OutputLinks(domain.PublishedSince(rows, since))))
	if err == nil && at.Before {
		return "Already in the thread, posted before: " + at.At + "\n", nil
	}
	return told(at, err, "Posted on "+root.Surface+", in the thread")
}

// wordsLine names the post of text at a thread's root after the turn note at seq since.
func wordsLine(id domain.TaskID, since int64, text string) string {
	sum := sha256.Sum256([]byte(text))
	return string(id) + "-" + strconv.FormatInt(since, 10) + "-" + hex.EncodeToString(sum[:8])
}

// endLine names the post at a thread's root of the answer whose message's row the agent's log names message. Each turn's
// end that reads the answer names it so, and nothing else does.
func endLine(id domain.TaskID, message string) string {
	return "end-" + string(id) + "-" + message
}

// Typed posts a line a person typed in moor to task id in the chat thread the task was started on, at once and as its
// own message: who typed it, in moor, then the words quoted. Its claim is the line's id, so it is posted once. A task with
// no thread gets nothing, and a post that fails is only logged: the line reached the agent all the same.
func (r *Replies) Typed(ctx context.Context, id domain.TaskID, by domain.Person, text, line string) {
	root, found, err := r.root(ctx, id)
	if err != nil || !found {
		logIf(ctx, err, "find the thread of a typed line", id)
		return
	}
	rep := domain.Reply{To: root, Key: domain.ReplyKey(line), More: r.taskURL(id), Unasked: domain.UnaskedAt(root, typedLine(by, text))}
	if _, err := r.d.Replier.Reply(ctx, rep); err != nil {
		slog.WarnContext(ctx, "post a typed line in its thread", "task", id, "err", err)
	}
}

// typedLine is a line by typed in moor as a thread reads it: who typed it, in moor, then the words as a quote.
func typedLine(by domain.Person, text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight("> "+l, " ")
	}
	return string(by) + " in moor:\n" + strings.Join(lines, "\n")
}
