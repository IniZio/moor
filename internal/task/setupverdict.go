package task

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// unprepared is why the Prepare task id may not end as done, empty when its rows say setup worked. Rows outlive the link
// to the host, which a deploy drops.
func (s *Service) unprepared(ctx context.Context, id domain.TaskID) (string, error) {
	const page = 500
	var rows []domain.EventRow
	for after := int64(0); ; after = rows[len(rows)-1].Seq {
		next, err := s.store.EventsAfter(ctx, id, after, page)
		if err != nil {
			return "", fmt.Errorf("read how the setup of %s ended: %w", id, err)
		}
		rows = append(rows, next...)
		if len(next) < page {
			break
		}
	}
	switch end, known := domain.SetupEndOf(rows, domain.MainBox); {
	case !known:
		return domain.ReasonSetupUnknown, nil
	case !end.Worked:
		return domain.SetupFailure(end.Output), nil
	}
	return "", nil
}
