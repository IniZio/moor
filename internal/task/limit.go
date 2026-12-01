package task

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// Limit is what the task's desk proxy reported of its model host: a usage limit that lasts, with its end when the host
// gave one, or with Cleared that an answer came through again.
type Limit struct {
	Host    string
	Until   time.Time
	Cleared bool
}

const untilMid = " until "

func (l Limit) note() string {
	detail := l.Host
	switch {
	case l.Cleared:
		detail = "cleared"
	case !l.Until.IsZero():
		detail += untilMid + l.Until.UTC().Format(time.RFC3339)
	}
	return domain.NoteText(domain.PhaseModelLimit, detail)
}

func limitOf(detail string) Limit {
	if detail == "cleared" {
		return Limit{Cleared: true}
	}
	host, until, _ := strings.Cut(detail, untilMid)
	at, _ := time.Parse(time.RFC3339, until)
	return Limit{Host: host, Until: at}
}

type Events interface {
	EventsAfter(ctx context.Context, id domain.TaskID, after int64, limit int) ([]domain.EventRow, error)
}

// CurrentLimit is the limit the task's newest model-limit note holds and when it was noted. held is false when the task
// has none, or its last one cleared.
func CurrentLimit(ctx context.Context, events Events, id domain.TaskID) (l Limit, at time.Time, held bool, err error) {
	const page = 500
	var after int64
	l.Cleared = true
	for {
		rows, err := events.EventsAfter(ctx, id, after, page)
		if err != nil {
			return Limit{}, time.Time{}, false, fmt.Errorf("events of %s: %w", id, err)
		}
		for _, r := range rows {
			if noted, ok := limitNote(r); ok {
				l, at = noted, r.At
			}
		}
		if len(rows) < page {
			return l, at, !l.Cleared, nil
		}
		after = rows[len(rows)-1].Seq
	}
}

func limitNote(r domain.EventRow) (Limit, bool) {
	var n domain.NoteData
	if r.Kind != domain.KindNote || json.Unmarshal(r.Data, &n) != nil {
		return Limit{}, false
	}
	phase, detail := domain.NotePhase(n.Text)
	return limitOf(detail), phase == domain.PhaseModelLimit
}

// ModelLimit notes a limit the task's desk proxy reported when it changes what the task's notes hold, so a report
// sent again, or a clear with no limit before it, adds nothing.
func (s *Service) ModelLimit(ctx context.Context, events Events, id domain.TaskID, l Limit) (Outcome, error) {
	was, _, held, err := CurrentLimit(ctx, events, id)
	if err != nil {
		return Outcome{}, err
	}
	changed := held
	if !l.Cleared {
		changed = !held || was.Host != l.Host || !was.Until.Equal(l.Until)
	}
	return s.simple(ctx, id, func(_ env, t domain.Task) (decision, error) {
		if !changed || (!t.State.Live() && t.State != domain.Done) {
			return decision{task: t}, nil
		}
		return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: l.note()}}}}, nil
	})
}
