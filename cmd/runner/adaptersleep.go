package main

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

func (h host) SleepBox(ctx context.Context, f wire.Fence, name domain.BoxName) (runner.Slept, error) {
	slept, err := h.d.SleepBox(ctx, keyOf(f), name)
	if err != nil {
		return runner.Slept{}, fmt.Errorf("sleep the Box: %w", err)
	}
	return runner.Slept(slept), nil
}
