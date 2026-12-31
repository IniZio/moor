package machine

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// boxStates folds the task's rows to its Boxes. A runner before lazy Boxes made main with the task, and no other.
func (h *holding) boxStates(ctx context.Context, t domain.Task) ([]domain.NamedBox, error) {
	if !h.lazy() {
		return []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxReady}}, nil
	}
	rows, err := h.c.rowsOf(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	return domain.BoxStatesOf(rows), nil
}

func (c *Control) rowsOf(ctx context.Context, id domain.TaskID) ([]domain.EventRow, error) {
	var rows []domain.EventRow
	after := int64(0)
	for {
		page, err := c.cfg.Store.EventsAfter(ctx, id, after, rowPage)
		if err != nil {
			return nil, fmt.Errorf("box of %s: read its rows: %w", id, err)
		}
		rows = append(rows, page...)
		if len(page) < rowPage {
			return rows, nil
		}
		after = page[len(page)-1].Seq
	}
}

const rowPage = 500
