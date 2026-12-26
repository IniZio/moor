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

// ReplyFailed keeps why a reply to a person who wrote outside moor was not posted, as an error row a person reads. It
// moves nothing: the task goes on.
func (s *Service) ReplyFailed(ctx context.Context, id domain.TaskID, why string) (Outcome, error) {
	return s.simple(ctx, id, func(_ env, t domain.Task) (decision, error) {
		return decision{task: t, rows: []row{{domain.KindError, domain.ErrorData{Text: why}}}}, nil
	})
}

// RecordOutput records one write of the task that its forge accepted. A report of the same write again adds a row
// that domain.OutputsOf folds into the same output.
func (s *Service) RecordOutput(ctx context.Context, id domain.TaskID, d domain.OutputData) (Outcome, error) {
	return s.simple(ctx, id, func(_ env, t domain.Task) (decision, error) {
		return decision{task: t, rows: []row{{domain.KindOutput, d}}}, nil
	})
}
