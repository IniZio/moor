package runner

import (
	"slices"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// launchNotes are the steps the runner took to start a task, in order: the desk and Box up, the repository checked
// out, its setup line run when it has one, the prompt in the session. checkedOut says what was checked out, such as
// "main at 5f0e2b19c4d7", and setUp the setup line and its output, or nothing.
func (r *Runner) launchNotes(checkedOut, setUp string) []string {
	notes := r.checkoutNotes(checkedOut)
	if setUp != "" {
		notes = append(notes, domain.NoteText(domain.PhaseSetup, setUp))
	}
	return append(notes, domain.PhasePrompt)
}

func (r *Runner) checkoutNotes(checkedOut string) []string {
	return []string{domain.NoteText(domain.PhaseDesk, r.cfg.Machine), domain.PhaseBox, domain.NoteText(domain.PhaseCheckout, checkedOut)}
}

// noteCheckout sends the notes up to the checkout when it ends, so a long setup line shows what was checked out.
func (r *Runner) noteCheckout(j *job, f wire.Fence, checkedOut string) {
	for _, text := range r.checkoutNotes(checkedOut) {
		r.send(j, f, text)
	}
}

// send keeps a note of the launch f and emits it, once: a note the launch has already, such as one a repeated start
// finds again, sends nothing, and the portal gets them again from the levels of each watch it opens. A note of a
// newer launch drops those of the older. The running note of the setup line is a level: its newer text replaces the one
// kept, and the note of the line having run drops it.
func (r *Runner) send(j *job, f wire.Fence, text string) {
	phase, _ := domain.NotePhase(text)
	running := func(l wire.TaskWatchLine) bool {
		p, _ := domain.NotePhase(l.Text)
		return p == domain.PhaseSetupRunning
	}
	r.mu.Lock()
	if j.noted != f {
		j.noted, j.notes = f, nil
	}
	switch i := slices.IndexFunc(j.notes, running); {
	case phase == domain.PhaseSetup:
		j.notes = slices.DeleteFunc(j.notes, running)
	case phase == domain.PhaseSetupRunning && i >= 0:
		if j.notes[i].Text == text {
			r.mu.Unlock()
			return
		}
		j.notes[i].Text = text
		l := j.notes[i]
		r.mu.Unlock()
		r.hub.emit(l)
		return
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
