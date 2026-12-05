package machine

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// ForgeClone asks the task's runner to check repo out beside its session: at the commit its start record holds, or for
// a repository the record has none of, at ref or the default branch's tip, whose commit it then records. A runner
// before ProtoForgeClone is refused as old, asked nothing.
func (c *Control) ForgeClone(ctx context.Context, id domain.TaskID, repo domain.Repo, ref string) (wire.ForgeCloneReply, error) {
	var out wire.ForgeCloneReply
	h, err := c.holder(ctx, id)
	if err != nil {
		return out, err
	}
	if h.proto < wire.ProtoForgeClone {
		return out, fmt.Errorf("forge clone of %s: its runner speaks protocol %d, before %d, which clones: %w: %w",
			id, h.proto, wire.ProtoForgeClone, domain.ErrOldRunner, domain.ErrRefused)
	}
	t, err := h.runningHere(ctx, id)
	if err != nil {
		return out, err
	}
	if t.Layout() != domain.LayoutPerRepo {
		return out, fmt.Errorf("%w: this task keeps one work tree at %s, so it checks out no other repository beside it", domain.ErrRefused, domain.Workspace)
	}
	commit, err := t.Lock.CloneCommit(repo, ref)
	if err != nil {
		return out, err
	}
	rs := wire.RepoStart{Repo: wire.Repo{Host: string(repo.Host), Path: string(repo.Path)}, Commit: string(commit)}
	if commit == "" {
		rs.Ref = ref
	}
	if err := call(ctx, h.link, wire.KindForgeClone, wire.ForgeClone{Fence: fenceOf(t), Repo: rs, Images: h.images(t.Lock)}, &out); err != nil {
		return out, fmt.Errorf("forge clone of %s in %s: %w", repo, id, err)
	}
	if c.cfg.Cloned == nil || (commit != "" && t.Lock.TreeOf(repo)) {
		return out, nil
	}
	if commit == "" {
		commit = domain.Commit(out.Commit)
	}
	if err := c.cfg.Cloned(ctx, id, repo, commit); err != nil {
		return out, fmt.Errorf("record the clone of %s in %s: %w", repo, id, err)
	}
	return out, nil
}
