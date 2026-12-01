package machine

import (
	"context"
	"errors"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// GitCache keeps a machine's git mirror rows from what its runner lists, with those a container mounts, and has it
// remove those that should go, learning which a container mounts.
type GitCache interface {
	Tidy(ctx context.Context, machine domain.RunnerID,
		list func(context.Context) ([]domain.MirrorRow, []domain.Repo, error),
		remove func(context.Context, []domain.Repo) ([]domain.Repo, error),
	) error
}

// gitCacheEvery is how often a machine lists its mirrors: each list reads every mirror's size on its disk.
const gitCacheEvery = 5 * time.Minute

// tidyGitCache runs a tidy of the machine's mirrors in the background, at most once per gitCacheEvery. A runner that
// does not know the ops is asked no more on this link.
func (h *holding) tidyGitCache(ctx context.Context) {
	g := h.c.cfg.GitCache
	now := h.c.cfg.Clock.Now()
	if g == nil || h.noGitCache.Load() || (!h.gitTidiedAt.IsZero() && now.Sub(h.gitTidiedAt) < gitCacheEvery) || !h.gitTidying.CompareAndSwap(false, true) {
		return
	}
	h.gitTidiedAt = now
	h.wg.Go(func() {
		defer h.gitTidying.Store(false)
		if err := g.Tidy(ctx, h.id, gitLink{h}.list, gitLink{h}.remove); err != nil && ctx.Err() == nil && !h.noGitCache.Load() {
			h.log.Warn("git mirror tidy", "err", err)
		}
	})
}

// gitLink asks the machine's runner over the link.
type gitLink struct{ h *holding }

func (l gitLink) refused(err error) error {
	if errors.Is(err, &wire.Error{Code: wire.CodeUnknownOp}) {
		l.h.noGitCache.Store(true)
		l.h.log.Info("the runner has no git cache ops; its mirrors are not tidied on this link")
	}
	return err
}

// list takes the last refresh as the last use, since every start refreshes the mirror it reads.
func (l gitLink) list(ctx context.Context) ([]domain.MirrorRow, []domain.Repo, error) {
	var reply wire.GitCacheListReply
	if err := call(ctx, l.h.link, wire.KindGitCacheList, wire.GitCacheList{}, &reply); err != nil {
		return nil, nil, l.refused(err)
	}
	rows := make([]domain.MirrorRow, 0, len(reply.Mirrors))
	var busy []domain.Repo
	for _, m := range reply.Mirrors {
		repo := domainRepo(m.Repo)
		rows = append(rows, domain.MirrorRow{
			Repo: repo, Branch: m.Branch, Tip: domain.Commit(m.Tip), SizeBytes: m.SizeBytes, Packs: m.Packs, FilledAt: m.FilledAt,
			RefreshedAt: m.RefreshedAt, UsedAt: m.RefreshedAt, FirstFillSeconds: m.FirstFillSeconds, Failure: m.Failure,
		})
		if m.Busy {
			busy = append(busy, repo)
		}
	}
	return rows, busy, nil
}

func (l gitLink) remove(ctx context.Context, repos []domain.Repo) ([]domain.Repo, error) {
	ask := wire.GitCacheRemove{Repos: make([]wire.Repo, len(repos))}
	for i, r := range repos {
		ask.Repos[i] = wire.Repo{Host: string(r.Host), Path: string(r.Path)}
	}
	var reply wire.GitCacheRemoveReply
	if err := call(ctx, l.h.link, wire.KindGitCacheRemove, ask, &reply); err != nil {
		return nil, l.refused(err)
	}
	busy := make([]domain.Repo, len(reply.Busy))
	for i, r := range reply.Busy {
		busy[i] = domainRepo(r)
	}
	return busy, nil
}

func domainRepo(r wire.Repo) domain.Repo {
	return domain.Repo{Host: domain.RepoHost(r.Host), Path: domain.RepoPath(r.Path)}
}
