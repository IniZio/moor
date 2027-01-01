package main

import (
	"context"
	"fmt"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func (h host) RemoveWarm(ctx context.Context, keys []string) (wire.WarmRemoveReply, error) {
	got, err := h.d.RemoveWarm(ctx, keys)
	out := wire.WarmRemoveReply{Busy: got.Busy, Failed: got.Failed, Leftovers: got.Leftovers}
	for _, g := range got.Gone {
		out.Gone = append(out.Gone, wire.WarmGone{Key: g.Key, Image: g.Image, Volume: g.Volume, ImageBytes: g.ImageBytes, VolumeBytes: g.VolumeBytes})
	}
	if err != nil {
		return out, fmt.Errorf("remove warm states: %w", err)
	}
	return out, nil
}

func (h host) RemoveUnrecorded(ctx context.Context, known []string) ([]wire.WarmGone, error) {
	got, err := h.d.RemoveUnrecorded(ctx, known, time.Now().Add(-domain.WarmKeepUnused))
	var out []wire.WarmGone
	for _, g := range got {
		out = append(out, wire.WarmGone{Key: g.Key, Image: g.Image, Volume: g.Volume, ImageBytes: g.ImageBytes, VolumeBytes: g.VolumeBytes})
	}
	if err != nil {
		return out, fmt.Errorf("remove unrecorded warm states: %w", err)
	}
	return out, nil
}
