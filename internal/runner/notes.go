package runner

import (
	"slices"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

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
	if wire.Newer(j.noted, f) {
		r.mu.Unlock()
		return
	}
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
		j.notes[i].Text, j.notes[i].At = text, time.Now().UTC()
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
	l := wire.TaskWatchLine{Fence: f, Part: wire.NotePart, Text: text, At: time.Now().UTC()}
	j.notes = append(j.notes, l)
	r.mu.Unlock()
	r.hub.emit(l)
}

// tell sends a note the host tells outside any call. Each is new, such as a second move with the words of the first, so
// it replaces one of the same text.
func (r *Runner) tell(f wire.Fence, phase, detail string) {
	j, text := r.job(f.Task), domain.NoteText(phase, detail)
	r.mu.Lock()
	if j.noted == f {
		j.notes = slices.DeleteFunc(j.notes, func(l wire.TaskWatchLine) bool { return l.Text == text })
	}
	r.mu.Unlock()
	r.send(j, f, text)
}

// noted says whether the launch f has sent a note of phase.
func (r *Runner) noted(j *job, f wire.Fence, phase string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return j.noted == f && slices.ContainsFunc(j.notes, func(l wire.TaskWatchLine) bool {
		p, _ := domain.NotePhase(l.Text)
		return p == phase
	})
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
