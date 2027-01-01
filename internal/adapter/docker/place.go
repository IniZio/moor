package docker

import (
	"context"
	"fmt"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// Place is what a repository gives the agent before its work tree: Files at Commit, the default branch's tip when
// empty, from the repository's mirror into /workspace/<Dir>.
type Place struct {
	Repo   domain.Repo
	Dir    string
	Commit string
	Files  []string
}

// placeScript writes each file the commit holds, then lists the ones written in /workspace/.moor-imports/<dir>, which
// the desk's harness imports. A file the commit lacks, or whose blob the mirror lacks, is left out. It prints the commit,
// nothing for a commit the mirror lacks, as a fork's pull request head is.
// It holds the work tree's lock, as a checkout does, and a tree already checked out keeps its own files and commit. It
// marks the tree begun by moor, so a guarded checkout after one that failed takes the placed files as moor's own.
const placeScript = `set -eu
mirror=$1 commit=$2 dir=$3
shift 3
export GIT_NO_LAZY_FETCH=1
mkdir -p "/workspace/$dir" /workspace/.moor-imports
exec 7<"/workspace/$dir"
flock 7
list="/workspace/.moor-imports/.$dir"
: >"$list"
if [ -f "/workspace/$dir/.git/moor-checkout" ]; then
	for f; do if [ -f "/workspace/$dir/$f" ]; then echo "/workspace/$dir/$f" >>"$list"; fi; done
	mv -f "$list" "/workspace/.moor-imports/$dir"
	git -C "/workspace/$dir" rev-parse HEAD
	exit 0
fi
head=$(git --git-dir="$mirror" rev-parse --verify -q "${commit:-HEAD}^{commit}") || { rm -f "$list"; exit 0; }
mkdir -p "/workspace/$dir/.git"
: >"/workspace/$dir/.git/moor-begun"
for f; do
	if git --git-dir="$mirror" cat-file blob "$head:$f" >"/workspace/$dir/.$f.moor" 2>/dev/null; then
		mv -f "/workspace/$dir/.$f.moor" "/workspace/$dir/$f"
		echo "/workspace/$dir/$f" >>"$list"
	else
		rm -f "/workspace/$dir/.$f.moor"
	fi
done
mv -f "$list" "/workspace/.moor-imports/$dir"
echo "$head"`

// Place writes the files from the repository's mirror into the task's work tree volume, in a one-shot Box image
// container with no network, and gives the commit they came from, empty when the mirror lacks the commit.
func (d *Docker) Place(ctx context.Context, k Key, im Images, p Place) (string, error) {
	if err := checkTask(k.Task); err != nil {
		return "", err
	}
	name := d.name(k.Task, "place-"+p.Dir)
	if _, err := d.run(ctx, "rm", "-f", name); err != nil {
		return "", err
	}
	mount := domain.MirrorMount(p.Repo)
	args := append([]string{"run", "--rm", "--name", name}, d.labels(k, reader)...)
	args = append(args, "--network", "none", "--user", d.uid(), "--entrypoint", "sh", "-e", "HOME=/tmp",
		"-v", d.name(k.Task, volWorkspace)+":/workspace", "-v", domain.MirrorVolume(d.cfg.Prefix, d.uid(), p.Repo)+":"+mount+":ro",
		im.or(d.cfg.Images).Box, "-c", placeScript, "sh", mount, p.Commit, p.Dir)
	out, err := d.run(ctx, append(args, p.Files...)...)
	if err != nil {
		return "", fmt.Errorf("place the files of %s: %w", p.Repo, err)
	}
	return strings.TrimSpace(out), nil
}
