package task

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
)

// RecordNote adds a note row to the task's stream, which changes nothing else of it.
func (s *Service) RecordNote(ctx context.Context, id domain.TaskID, text string) (Outcome, error) {
	return s.simple(ctx, id, func(_ env, t domain.Task) (decision, error) {
		return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: text}}}}, nil
	})
}

// RecordScreen adds the row of a change of hands on the task's screen, kind KindScreenTaken or KindScreenReturned. It
// changes nothing else of the task.
func (s *Service) RecordScreen(ctx context.Context, id domain.TaskID, kind domain.EventKind, d domain.ScreenData) (Outcome, error) {
	return s.simple(ctx, id, func(_ env, t domain.Task) (decision, error) {
		return decision{task: t, rows: []row{{kind, d}}}, nil
	})
}

// ReplyFailed keeps why the reply to the line a person wrote outside moor was not posted, as a note the thread shows
// under that line. It moves nothing: the task goes on.
func (s *Service) ReplyFailed(ctx context.Context, id domain.TaskID, line, why string) (Outcome, error) {
	return s.RecordNote(ctx, id, domain.NoteText(domain.PhaseReplyFailed, domain.ReplyFailedDetail(line, why)))
}

// RecordOutput records one write of the task that its forge accepted. A report of the same write again adds a row
// that domain.OutputsOf folds into the same output.
func (s *Service) RecordOutput(ctx context.Context, id domain.TaskID, d domain.OutputData) (Outcome, error) {
	return s.simple(ctx, id, func(_ env, t domain.Task) (decision, error) {
		return decision{task: t, rows: []row{{domain.KindOutput, d}}}, nil
	})
}
