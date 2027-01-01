package main

import (
	"context"

	"github.com/IniZio/moor/internal/wire"
)

func (h *fakeHost) RemoveUnrecorded(context.Context, []string) ([]wire.WarmGone, error) {
	return nil, nil
}
