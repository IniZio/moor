package machine

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// ForgeClone asks the task's runner to check repo out beside its session: at the commit its start record holds, or for
// a repository the record has none of, at ref or the default branch's tip, whose commit it then records. The checkout
// and its record outlive a caller that gives up, so a later start reads the commit that was checked out.
func (c *Control) ForgeClone(ctx context.Context, id domain.TaskID, repo domain.Repo, ref string) (wire.ForgeCloneReply, error) {
	var out wire.ForgeCloneReply
	h, err := c.holder(ctx, id)
	if err != nil {
		return out, err
	}
	t, l, err := h.launchHere(ctx, id)
	if err != nil {
		return out, err
	}
	if err := h.cloneProblem(ctx, t, repo); err != nil {
		return out, err
	}
	commit, err := t.Lock.CloneCommit(repo, ref)
	if err != nil {
		return out, fmt.Errorf("forge clone of %s in %s: %w", repo, id, err)
	}
	rs := wire.RepoStart{Repo: wire.Repo{Host: string(repo.Host), Path: string(repo.Path)}, Commit: string(commit)}
	if commit == "" {
		rs.Ref = ref
	}
	ctx = context.WithoutCancel(ctx)
	if err := call(ctx, h.link, wire.KindForgeClone, wire.ForgeClone{Fence: l.fence, Repo: rs, Images: h.images(t.Lock), Git: h.gitIdentityOf(ctx, t)}, &out); err != nil {
		return out, fmt.Errorf("forge clone of %s in %s: %w", repo, id, err)
	}
	return out, c.recordClone(ctx, t, repo, commit, domain.Commit(out.Commit))
}

// cloneProblem is why t checks no tree of repo out: one the rule a start gives trees by refuses, with the four lines of
// the forge's refusal, one work tree at /workspace, or a runner before ProtoForgeClone, asked nothing.
func (h *holding) cloneProblem(ctx context.Context, t domain.Task, repo domain.Repo) error {
	tree, err := h.c.Treeable(ctx, t)
	if err != nil {
		return err
	}
	if !tree(repo.String()) {
		h.c.noteRefused(ctx, domain.CloneRefused(t.ID, repo))
		return fmt.Errorf("%w: %s", domain.ErrRefused, domain.ForgeRefusal(repo, t.SpecRef(), "forge_clone", repo.String(), t.ReadListReaches(repo)))
	}
	if t.Layout() != domain.LayoutPerRepo {
		return fmt.Errorf("%w: this task keeps one work tree at %s, so it checks out no other repository beside it", domain.ErrRefused, domain.Workspace)
	}
	if h.proto < wire.ProtoForgeClone {
		return fmt.Errorf("forge clone of %s: its runner speaks protocol %d, before %d, which clones: %w: %w",
			t.ID, h.proto, wire.ProtoForgeClone, domain.ErrOldRunner, domain.ErrRefused)
	}
	return nil
}

// noteRefused records the refusal on its task, so the refused tool lists it. A failed record leaves the refusal as it is.
func (c *Control) noteRefused(ctx context.Context, h domain.BlockedHit) {
	if c.cfg.Refused == nil {
		return
	}
	if err := c.cfg.Refused(ctx, h); err != nil {
		c.cfg.Log.Warn("record a refusal", "task", h.Task, "err", err)
	}
}

// recordClone records the tree of repo in t's lock at the commit the lock had, or for one it had none of at the commit
// checked out. A tree the lock already records is left as it is.
func (c *Control) recordClone(ctx context.Context, t domain.Task, repo domain.Repo, recorded, got domain.Commit) error {
	if c.cfg.Cloned == nil || (recorded != "" && t.Lock.TreeOf(repo)) {
		return nil
	}
	if recorded == "" {
		recorded = got
	}
	if err := c.cfg.Cloned(ctx, t.ID, repo, recorded); err != nil {
		return fmt.Errorf("record the clone of %s in %s: %w", repo, t.ID, err)
	}
	return nil
}
