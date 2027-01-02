package main

import (
	"context"
	"fmt"
	"io"

	"github.com/IniZio/moor/internal/domain"
)

func (h host) SSH(ctx context.Context, task string, box domain.BoxName, key string, resume bool) (io.ReadWriteCloser, error) {
	c, err := h.d.SSH(ctx, domain.TaskID(task), boxOf(box), key, resume)
	if err != nil {
		return nil, fmt.Errorf("ssh into the Box: %w", err)
	}
	return c, nil
}
