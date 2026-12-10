package main

import (
	"context"
	"time"

	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// SaveWarm answers as a runner with no warm.save does, unless saves is set.
func (h *fakeHost) SaveWarm(_ context.Context, s wire.WarmSave) (wire.WarmState, error) {
	if !h.saves {
		return wire.WarmState{}, &wire.Error{Code: wire.CodeUnknownOp}
	}
	return wire.WarmState{Key: s.Key, Image: "img", Volume: "vol", BuiltAt: time.Now()}, nil
}

func (h *fakeHost) CheckWarm(context.Context, runner.WarmCheck) (wire.WarmCheckReply, error) {
	return wire.WarmCheckReply{Output: "all set"}, nil
}
