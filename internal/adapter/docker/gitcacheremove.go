package docker

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// RemoveGitCache removes the mirror of each repository unless a container mounts it, which it names busy, together
// with the repository's mirrors a Box of an earlier uid filled. A repository with no mirror here is skipped. A failed
// removal is joined into the error and the others go on.
func (d *Docker) RemoveGitCache(ctx context.Context, repos []domain.Repo) (GitCacheRemoval, error) {
	mirrorVolumes.Lock()
	defer mirrorVolumes.Unlock()
	var out GitCacheRemoval
	var errs []error
	for _, r := range repos {
		vols, err := d.lines(ctx, "volume", "ls", "-q", "--filter", "label="+labelProduct+"="+d.cfg.Prefix,
			"--filter", "label="+domain.GitCacheLabel+"="+domain.MirrorKey(r))
		if err == nil && len(vols) == 0 {
			continue
		}
		busy := false
		for _, vol := range vols {
			b, rerr := d.removeMirror(ctx, vol)
			busy, err = busy || b, errors.Join(err, rerr)
		}
		switch {
		case busy:
			out.Busy = append(out.Busy, r)
		case err != nil:
			errs = append(errs, fmt.Errorf("remove the git cache of %s: %w", domain.MirrorKey(r), err))
		default:
			out.Gone = append(out.Gone, r)
		}
	}
	return out, errors.Join(errs...)
}

// removeMirror removes the mirror volume, or says a container mounts it.
func (d *Docker) removeMirror(ctx context.Context, vol string) (bool, error) {
	busy, err := d.mirrorBusy(ctx, vol)
	if err == nil && !busy {
		_, err = d.run(ctx, "volume", "rm", vol)
		busy = err != nil && strings.Contains(err.Error(), "in use")
	}
	if busy {
		return true, nil
	}
	return false, err
}
