package runner

import (
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// gitCacheList answers the mirrors this machine holds, for the portal to keep their rows and judge which go.
func (r *Runner) gitCacheList(st Stream) error {
	if err := decode(st, &wire.GitCacheList{}); err != nil {
		return err
	}
	got, err := r.cfg.Host.ListGitCache(r.ctx)
	if err != nil {
		return fmt.Errorf("list git mirrors: %w", err)
	}
	out := wire.GitCacheListReply{}
	for _, m := range got {
		row := m.Row
		out.Mirrors = append(out.Mirrors, wire.GitMirror{
			Repo: wireRepo(row.Repo), Branch: row.Branch, Tip: string(row.Tip), SizeBytes: row.SizeBytes, Packs: row.Packs,
			FilledAt: row.FilledAt, RefreshedAt: row.RefreshedAt, FirstFillSeconds: row.FirstFillSeconds, Failure: row.Failure, Busy: m.Busy,
		})
	}
	return reply(st, out)
}

// gitCacheRemove removes the mirrors the portal names, except one a container mounts, and answers which went.
func (r *Runner) gitCacheRemove(st Stream) error {
	var b wire.GitCacheRemove
	if err := decode(st, &b); err != nil {
		return err
	}
	repos := make([]domain.Repo, len(b.Repos))
	for i, w := range b.Repos {
		repos[i] = domain.Repo{Host: domain.RepoHost(w.Host), Path: domain.RepoPath(w.Path)}
		if !repos[i].Complete() {
			return fmt.Errorf("%w: a git mirror to remove names no repository: %+v", errBadRequest, w)
		}
	}
	got, err := r.cfg.Host.RemoveGitCache(r.ctx, repos)
	out := wire.GitCacheRemoveReply{}
	for _, g := range got.Gone {
		r.cfg.Log.Info("removed a git mirror", "repo", domain.MirrorKey(g))
		out.Gone = append(out.Gone, wireRepo(g))
	}
	for _, b := range got.Busy {
		r.cfg.Log.Info("kept a git mirror a container mounts", "repo", domain.MirrorKey(b))
		out.Busy = append(out.Busy, wireRepo(b))
	}
	if err != nil {
		return fmt.Errorf("remove git mirrors: %w", err)
	}
	return reply(st, out)
}

func wireRepo(r domain.Repo) wire.Repo { return wire.Repo{Host: string(r.Host), Path: string(r.Path)} }
