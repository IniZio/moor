package machine

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// warmBudget bounds one warm build on the runner.
const warmBudget = 2 * time.Hour

// noMessage is why a build failed when the runner's error says nothing on its first line, so it still ends failed.
const noMessage = "the host reported an error with no message"

// warmBuild sends the machine's next warm build unless one is under way from this link. A build the runner failed is
// recorded as failed. One cut short by the link, or answered busy by a runner about to update, stays building, and the
// next link sends it again, which the runner joins or answers at once from the state it made.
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
			err = w.Done(ctx, b, warmStateOf(reply.State), "")
		case errors.As(err, &we) && we.Code != wire.CodeCancelled && we.Code != wire.CodeBusy:
			reason, output := failureOf(we.Msg)
			err = w.Done(ctx, b, domain.WarmState{Output: output}, reason)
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

// failureOf splits a runner's error into why the build failed, its first line, and the output after it.
func failureOf(msg string) (reason, output string) {
	reason, output, _ = strings.Cut(msg, "\n")
	if strings.TrimSpace(reason) == "" {
		reason = noMessage
	}
	return reason, output
}

// sweepEvery is how often the machine is asked to clear what a warm build that died left, with nothing else to remove.
const sweepEvery = time.Minute

// tidyWarm has the warm service drop the machine's warm states that should go, one pass at a time, in the background,
// since removing a large state takes a while. A runner that does not know the op is asked no more on this link.
func (h *holding) tidyWarm(ctx context.Context) error {
	w := h.c.cfg.Warm
	if w == nil || h.proto < wire.ProtoWarm || h.noRemove.Load() || !h.tidying.CompareAndSwap(false, true) {
		return nil
	}
	now := h.c.cfg.Clock.Now()
	sweep := now.Sub(h.sweptAt) >= sweepEvery
	if sweep {
		h.sweptAt = now
	}
	remove := func(ctx context.Context, keys []string) ([]string, error) { return h.removeWarm(ctx, keys, sweep) }
	h.wg.Go(func() {
		defer h.tidying.Store(false)
		if err := w.Tidy(ctx, h.id, sweep, remove); err != nil && ctx.Err() == nil {
			h.log.Warn("warm tidy", "err", err)
		}
	})
	return nil
}

// removeWarm asks the runner to remove the keys, except those a start under way chose, and those it found busy while
// the same task containers were up: those are busy still. With nothing left to ask, the runner is asked only to sweep.
// A key the runner failed to remove is kept too, and asked again on the next pass. A sweep also names the keys moor
// knows on the machine, for the runner to remove the old warm objects of any other.
func (h *holding) removeWarm(ctx context.Context, keys []string, sweep bool) ([]string, error) {
	h.mu.Lock()
	users := h.users
	held := slices.DeleteFunc(slices.Clone(keys), func(k string) bool { return h.picked[k] == 0 })
	still := slices.DeleteFunc(slices.Clone(keys), func(k string) bool { return h.busyUsers != users || !slices.Contains(h.busy, k) })
	h.mu.Unlock()
	ask := slices.DeleteFunc(slices.Clone(keys), func(k string) bool { return slices.Contains(held, k) || slices.Contains(still, k) })
	if len(ask) == 0 && !sweep {
		return still, nil
	}
	var reply wire.WarmRemoveReply
	body := wire.WarmRemove{Keys: ask}
	if sweep && h.proto >= wire.ProtoWarmKnown {
		body.Known = h.known(ctx)
	}
	err := call(ctx, h.link, wire.KindWarmRemove, body, &reply)
	if errors.Is(err, &wire.Error{Code: wire.CodeUnknownOp}) {
		h.noRemove.Store(true)
	}
	busy := append(still, reply.Busy...)
	if err == nil {
		h.mu.Lock()
		h.busy, h.busyUsers = busy, users
		h.mu.Unlock()
	}
	h.forgetGone(ctx, ask, reply.Gone)
	return slices.Concat(held, busy, reply.Failed), err
}

// known is the key of each of the machine's warm rows and each key a start under way holds. Nil when the rows cannot be
// read, so the runner removes no warm object for want of a row.
func (h *holding) known(ctx context.Context) *[]string {
	keys, err := h.c.cfg.Warm.Known(ctx, h.id)
	if err != nil {
		h.log.Warn("warm keys not read", "err", err)
		return nil
	}
	h.mu.Lock()
	keys = append(slices.Collect(maps.Keys(h.picked)), keys...)
	h.mu.Unlock()
	slices.Sort(keys)
	keys = append([]string{}, slices.Compact(keys)...)
	return &keys
}

// pick holds the warm state a start chose against removal until unpick ends the hold, and names it to the runner.
func (h *holding) pick(st domain.WarmState) *wire.WarmState {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.picked == nil {
		h.picked = map[string]int{}
	}
	h.picked[st.Key]++
	return &wire.WarmState{Key: st.Key, Image: st.Image, Volume: st.Volume, BuiltAt: st.BuiltAt, Commit: st.Commit}
}

// unpick ends the hold a start's pickWarm put on its warm state, once the start is over. Nil is no state.
func (h *holding) unpick(w *wire.WarmState) {
	if w == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.picked[w.Key]--; h.picked[w.Key] <= 0 {
		delete(h.picked, w.Key)
	}
}

// noteUsers records which task containers the runner lists, so a warm state found busy is asked about again only
// once they change.
func (h *holding) noteUsers(listed []wire.ListedTask) {
	var names []string
	for _, lt := range listed {
		names = append(names, lt.Containers...)
	}
	slices.Sort(names)
	h.mu.Lock()
	h.users = strings.Join(names, ",")
	h.mu.Unlock()
}

// warmBuildOf is the op of a build. Its Box egress proxy goes by the build's name, with a token for that name alone.
func (h *holding) warmBuildOf(b domain.WarmBuild) wire.WarmBuild {
	r := b.Row
	out := wire.WarmBuild{
		Key: r.Key, Task: string(r.Build()), Repo: wire.Repo{Host: string(r.Repo.Host), Path: string(r.Repo.Path)},
		Commit: string(r.Commit), Dir: r.Dir, Setup: b.Setup, BudgetSeconds: int64(warmBudget / time.Second),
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
