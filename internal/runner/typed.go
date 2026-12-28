package runner

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// typedKept is how many typed lines a job keeps for the log to tell back, as a harness may never log some.
const typedKept = 100

// typedLine is a line the runner typed, as the log tells its copy back, and the mark that copy gets.
type typedLine struct {
	text string
	mark domain.Typed
}

// remember keeps the line l, which went in, until the log tells its copy, under typing. A line whose writer the sender
// did not name is not kept, and its copy is not marked.
func (r *Runner) remember(j *job, l heldLine) {
	if l.By == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	j.typed = append(j.typed, typedLine{text: strings.TrimSpace(l.Text), mark: domain.Typed{ID: l.ID, By: domain.Typist(l.By)}})
	j.typed = slices.Clone(j.typed[max(0, len(j.typed)-typedKept):])
}

// markTyped marks each of the log's rows that is the copy of a line the runner typed with the line's id and writer, and
// forgets the line, so the same words typed in the terminal later are not marked. Under mu.
func markTyped(j *job, rows []domain.TranscriptRow) {
	for i, row := range rows {
		var d domain.MessageData
		if row.Kind != domain.KindMessage || json.Unmarshal(row.Data, &d) != nil || d.Role != domain.RolePerson || d.Typed != nil {
			continue
		}
		k := slices.IndexFunc(j.typed, func(t typedLine) bool { return t.text == strings.TrimSpace(d.Text) })
		if k < 0 {
			continue
		}
		mark := j.typed[k].mark
		d.Typed = &mark
		j.typed = slices.Delete(j.typed, k, k+1)
		if b, err := json.Marshal(d); err == nil {
			rows[i].Data = b
		}
	}
}
