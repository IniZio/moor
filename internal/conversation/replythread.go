package conversation

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// TurnAnswered refuses a second reply in one turn of a task with a chat thread.
const TurnAnswered = "Not posted: this turn's answer is already in the thread; a turn posts once."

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

// replyInThread posts text at the root of the thread, as the one answer of the turn in progress.
func (r *Replies) replyInThread(ctx context.Context, id domain.TaskID, t domain.Task, rows []domain.EventRow, root domain.Origin, text string) (string, error) {
	turn := domain.ReadTurn(id, t.Run, rows, false)
	if turn.Reply != nil {
		return "", Refusal(TurnAnswered)
	}
	at, err := r.post(ctx, id, threadTarget(root, turn), text, domain.OutputLinks(domain.PublishedSince(rows, turn.Before)))
	return told(at, err, "Posted on "+root.Surface+", in the thread")
}
