package main

import (
	"context"

	"github.com/IniZio/moor/internal/wire"
)

func (h *fakeHost) RemoveWarm(context.Context, []string) (wire.WarmRemoveReply, error) {
	return wire.WarmRemoveReply{}, nil
}
