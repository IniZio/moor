package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// TurnAnswered refuses a reply to a turn whose answer an earlier try posted.
const TurnAnswered = "Not posted: this turn's answer is already in the thread; a turn posts once."

// turnLookback is how many rows that may have begun a turn are read back for the line that began one: a turn begins
// with one line, and the lines typed while it runs wait for it.
const turnLookback = 64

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

// began reads the line that began a turn of task id: the turn going on for an end of 0, else the turn the note at seq end
// ended, whose turn before ended at seq prev.
func (r *Replies) began(ctx context.Context, id domain.TaskID, end, prev int64) (domain.TurnBegin, error) {
	rows, err := r.d.Threads.TurnRows(ctx, id, end, turnLookback)
	if err != nil {
		return domain.TurnBegin{}, fmt.Errorf("read the turns of %s: %w", id, err)
	}
	return domain.BeganTurn(id, rows, end > 0, prev), nil
}

// replyInThread posts text at the root of the thread, as the one answer of the turn going on, and says whether it spoke
// for the turn. A turn a mention outside a chat began is the mention's, answered as a task with no thread answers it.
func (r *Replies) replyInThread(ctx context.Context, id domain.TaskID, rows []domain.EventRow, root domain.Origin, text string) (string, bool, error) {
	b, err := r.began(ctx, id, 0, 0)
	if err != nil {
		return "", true, err
	}
	if b.Mention != nil && !domain.ChatSurface(b.Mention.Origin.Surface) {
		return "", false, nil
	}
	tg := threadTarget(root, b)
	at, err := r.post(ctx, id, tg, r.compose(id, tg, text, "", domain.OutputLinks(domain.PublishedSince(rows, b.Seq))))
	said, err := told(at, err, "Posted on "+root.Surface+", in the thread")
	return said, true, err
}

// turnNotes are the seqs of the newest turn note of rows and of the one before it, 0 for none.
func turnNotes(rows []domain.EventRow) (end, prev int64) {
	for i := len(rows) - 1; i >= 0 && prev == 0; i-- {
		var n domain.NoteData
		if rows[i].Kind != domain.KindNote || json.Unmarshal(rows[i].Data, &n) != nil {
			continue
		}
		if phase, _ := domain.NotePhase(n.Text); phase != domain.PhaseTurn {
			continue
		}
		if end == 0 {
			end = rows[i].Seq
		} else {
			prev = rows[i].Seq
		}
	}
	return end, prev
}

// lastWords are what the agent last said after the row with seq after and before the one with seq before.
func lastWords(rows []domain.EventRow, after, before int64) string {
	for i := len(rows) - 1; i >= 0; i-- {
		var d domain.MessageData
		r := rows[i]
		if r.Seq <= after || r.Seq >= before || r.Kind != domain.KindMessage || json.Unmarshal(r.Data, &d) != nil {
			continue
		}
		if d.Role == domain.RoleAgent && d.Source == domain.SourceTranscript && strings.TrimSpace(d.Text) != "" {
			return d.Text
		}
	}
	return ""
}
