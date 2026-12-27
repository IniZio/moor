package task

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
)

// CheckFailed notes on the task that its check could not be made or changed, and why. It notes once: the first
// reason stays, since the next calls fail for the same missing permission. The task and its answer are not touched.
func (s *Service) CheckFailed(ctx context.Context, id domain.TaskID, reason string) (Outcome, error) {
	return s.noteOnce(ctx, id, domain.PhaseCheckFailed, reason)
}

// PicturesFailed notes on the task that the pictures of its summary could not be stored where its answer shows them,
// and why. It notes once, like CheckFailed.
func (s *Service) PicturesFailed(ctx context.Context, id domain.TaskID, reason string) (Outcome, error) {
	return s.noteOnce(ctx, id, domain.PhasePicturesFailed, reason)
}

// SlackFailed notes on the task that its post to its repository's Slack channel failed, and why. It notes once, like
// CheckFailed.
func (s *Service) SlackFailed(ctx context.Context, id domain.TaskID, reason string) (Outcome, error) {
	return s.noteOnce(ctx, id, domain.PhaseSlackFailed, reason)
}

// SessionNotSaved notes once on the task that its agent's session was not saved, and why.
func (s *Service) SessionNotSaved(ctx context.Context, id domain.TaskID, reason string) (Outcome, error) {
	return s.noteOnce(ctx, id, domain.PhaseSessionNotSaved, reason)
}

// AccessLacks notes once on the task that its GitHub token went without optional areas the installation does not hold,
// with the sentence a person reads, Lack.Detail. A task has at most one, however many tokens it is given.
func (s *Service) AccessLacks(ctx context.Context, id domain.TaskID, l domain.Lack) (Outcome, error) {
	if l.None() {
		return Outcome{}, nil
	}
	return s.noteOnce(ctx, id, domain.PhaseGitHubAccess, l.Detail())
}

func (s *Service) noteOnce(ctx context.Context, id domain.TaskID, phase, reason string) (Outcome, error) {
	return s.apply(ctx, id, func(ctx context.Context, _ env, t domain.Task) (decision, error) {
		_, noted, err := s.store.NewestNote(ctx, id, phase)
		if err != nil || noted {
			return decision{task: t}, wrapIf("look for the "+phase+" note of "+string(id), err)
		}
		text := domain.NoteText(phase, reason)
		return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: text}}}}, nil
	})
}
