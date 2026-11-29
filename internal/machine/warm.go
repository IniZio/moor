package machine

import (
	"context"
	"errors"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// warmBudget bounds one warm build on the runner.
const warmBudget = 2 * time.Hour

// warmBuild sends the machine's next warm build unless one is under way from this link. A build the runner failed is
// recorded as failed. One cut short by the link stays building, and the next link sends it again, which the runner
// joins or answers at once from the state it made.
func (h *holding) warmBuild(ctx context.Context) error {
	w := h.c.cfg.Warm
	if w == nil || h.proto < wire.ProtoWarm || !h.warming.CompareAndSwap(false, true) {
		return nil
	}
	b, ok, err := w.Next(ctx, h.id)
	if err != nil || !ok {
		h.warming.Store(false)
		return err //nolint:wrapcheck // the warm service names the machine
	}
	h.wg.Go(func() {
		defer h.warming.Store(false)
		var reply wire.WarmBuildReply
		err := call(ctx, h.link, wire.KindWarmBuild, h.warmBuildOf(b), &reply)
		var we *wire.Error
		switch {
		case err == nil:
			s := reply.State
			err = w.Done(ctx, b, domain.WarmState{Key: s.Key, Image: s.Image, Volume: s.Volume, BuiltAt: s.BuiltAt, Commit: s.Commit}, "")
		case errors.As(err, &we) && we.Code != wire.CodeCancelled:
			err = w.Done(ctx, b, domain.WarmState{}, we.Msg)
		default:
			h.log.Info("warm build cut short", "repo", b.Row.Repo, "err", err)
			return
		}
		if err != nil {
			h.log.Warn("warm build not recorded", "repo", b.Row.Repo, "err", err)
		}
	})
	return nil
}

// warmBuildOf is the op of a build. Its Box egress proxy goes by the build's name, with a token for that name alone.
func (h *holding) warmBuildOf(b domain.WarmBuild) wire.WarmBuild {
	r := b.Row
	out := wire.WarmBuild{
		Key: r.Key, Task: string(r.Build()), Repo: wire.Repo{Host: string(r.Repo.Host), Path: string(r.Repo.Path)},
		Commit: string(r.Commit), Setup: b.Setup, BudgetSeconds: int64(warmBudget / time.Second),
	}
	if h.c.cfg.Access != nil {
		a := h.c.cfg.Access(domain.Task{ID: r.Build(), Repo: r.Repo})
		out.Proxies = wire.ProxyAccess{Portal: a.Portal, BoxToken: a.BoxToken}
	}
	for _, p := range b.Patches {
		out.Patches = append(out.Patches, wire.Patch{Name: p.Name, Diff: p.Diff})
	}
	if im := h.c.cfg.Images; im != (wire.Images{}) {
		out.Images = &im
	}
	return out
}
