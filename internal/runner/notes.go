package runner

import (
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// launchNotes are the steps the runner took to start a task, in order: the desk and Box up, the repository checked
// out, its setup line run when it has one, the prompt in the session. checkedOut says what was checked out, such as
// "main at 5f0e2b19c4d7", and setUp the setup line and its output, or nothing.
func (r *Runner) launchNotes(checkedOut, setUp string) []string {
	notes := []string{
		domain.NoteText(domain.PhaseDesk, r.cfg.Machine), domain.PhaseBox,
		domain.NoteText(domain.PhaseCheckout, checkedOut),
	}
	if setUp != "" {
		notes = append(notes, domain.NoteText(domain.PhaseSetup, setUp))
	}
	return append(notes, domain.PhasePrompt)
}

// send keeps a note of the launch f and emits it, once: a note the launch has already, such as one a repeated start
// finds again, sends nothing, and the portal gets them again from the levels of each watch it opens. A note of a
// newer launch drops those of the older.
func (r *Runner) send(j *job, f wire.Fence, text string) {
	r.mu.Lock()
	if j.noted != f {
		j.noted, j.notes = f, nil
	}
	for _, n := range j.notes {
		if n.Text == text {
			r.mu.Unlock()
			return
		}
	}
	l := wire.TaskWatchLine{Fence: f, Part: wire.NotePart, Text: text}
	j.notes = append(j.notes, l)
	r.mu.Unlock()
	r.hub.emit(l)
}

// upNote is what the host tells of a step of Up, sent as it happens. The desk's note names this machine.
func (r *Runner) upNote(j *job, f wire.Fence) func(phase, detail string) {
	return func(phase, detail string) {
		if phase == domain.PhaseDesk {
			detail = r.cfg.Machine
		}
		r.send(j, f, domain.NoteText(phase, detail))
	}
}

// note sends the launch f's notes that the host did not already tell as it went.
func (r *Runner) note(j *job, f wire.Fence, checkedOut, setUp string) {
	for _, text := range r.launchNotes(checkedOut, setUp) {
		r.send(j, f, text)
	}
}
