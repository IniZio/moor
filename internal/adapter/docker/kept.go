package docker

import (
	"context"
	"fmt"
	"strings"
)

// keptDir, in the golden volume, holds the files git ignored once setup ended, in tree/, and their commit and origin URL.
const keptDir = "moor-kept"

const tarKeep = "--xattrs --xattrs-include=* --acls --numeric-owner"

// keepScript gives the Box user the folders tar makes above a saved file as root, which owns nothing else in a Box.
const keepScript = `set -euo pipefail
box=$1 commit=$2 origin=$3 kept=/to/` + keptDir + `
cd "/from/$4"
git() { setpriv --reuid "$box" --regid "$box" --clear-groups git -c core.fsmonitor=false -c core.hooksPath=/dev/null "$@"; }
ignored() {
	git -C "./$1" ls-files -z --others --ignored --exclude-standard --directory |
		while IFS= read -r -d '' p; do printf '%s\0' "./$1$p"; done
}
{
	ignored ""
	git submodule --quiet foreach --recursive 'printf "%s/\0" "$displaypath"' </dev/null | while IFS= read -r -d '' m; do ignored "$m"; done
} >/tmp/kept
mkdir -p "$kept/tree"
tar ` + tarKeep + ` --null -T /tmp/kept -cSf - | tar ` + tarKeep + ` -xpf - -C "$kept/tree"
find "$kept" -user 0 -exec chown -h "$box:$box" {} +
printf '%s\n' "$origin" >"$kept/origin"
printf '%s\n' "$commit" >"$kept/commit"`

func (d *Docker) keepIgnored(ctx context.Context, k Key, c Checkout, box, commit, golden string) error {
	im, err := d.run(ctx, "container", "inspect", "--format", "{{.Config.Image}}", box)
	if err != nil {
		return err
	}
	_, err = d.keptRun(ctx, k, strings.TrimSpace(im), []string{"-v", d.name(k.Task, volWorkspace) + ":/from:ro", "-v", golden + ":/to"},
		keepScript, d.uid(), commit, c.URL, c.Dir)
	if err != nil {
		return fmt.Errorf("save the files git ignores: %w", err)
	}
	return nil
}

// putBackScript puts each saved path the work tree lacks back, once, and prints its marker: the saved commit, then the
// paths. The pull request controls the tree, so the walk enters no symbolic link and runs nothing of the repository's.
// Files are copied beside the tree and moved in whole, so a run cut short leaves no half folder, and its plan names what
// it moved. A tree setup already ran in is left as it is.
// One tar makes some 12,000 files a second, so many run at once. The folders come first, and again last for their times.
// Files with several hard links go through one tar, which keeps them linked.
const putBackScript = `set -euo pipefail
box=$1 tree=/to${2:+/$2} kept=/from/` + keptDir + `
[ -f "$kept/commit" ] && [ ! -L "$tree" ] && [ -d "$tree" ] || exit 0
cd "$tree"
[ ! -L .git ] && [ -d .git ] || exit 0
marker=.git/moor-kept
if [ -f $marker ]; then cat $marker; exit 0; fi
[ ! -e .git/moor-setup.lock ] || exit 0
[ "$(git config --file .git/config --get remote.origin.url)" = "$(cat "$kept/origin")" ] || exit 0
shopt -s dotglob nullglob
absent() {
	local p q
	for p in "$kept/tree/$1"*; do
		q=$1${p##*/}
		if [ "${p##*/}" = .git ] || [ -L "$q" ]; then continue; fi
		if [ ! -e "$q" ]; then printf '%s\0' "$q"
		elif [ -d "$q" ] && [ -d "$p" ] && [ ! -L "$p" ]; then absent "$q/"; fi
	done
}
absent ./ >/tmp/absent
shopt -u nullglob
cat /tmp/absent >>$marker.plan
rm -rf $marker.new
mkdir $marker.new
export saved=$kept/tree new=$PWD/$marker.new
copy() { tar ` + tarKeep + ` -C "$saved" --no-recursion --null -T - -cSf - | tar ` + tarKeep + ` -xpf - -C "$new"; }
export -f copy
list() { (cd "$saved" && xargs -0r sh -c 'for p; do find "$p" '"$1"' -print0 || exit 1; done' sh </tmp/absent); }
list '-type d' >/tmp/folders
copy </tmp/folders
list '! -type d -links +1' | copy &
linked=$!
list '! -type d -links 1' | xargs -0r -n 1000 -P "$(nproc)" bash -o pipefail -c 'printf "%s\0" "$@" | copy' bash
wait $linked
copy </tmp/folders
while IFS= read -r -d '' p; do mv -nT -- "$marker.new/$p" "$p"; done </tmp/absent
rm -rf $marker.new
{ cat "$kept/commit"; sort -zu $marker.plan | tr '\n\0' '?\n' | sed 's#^\./##'; } >$marker.part
chown "$box:$box" $marker.part
rm $marker.plan
mv $marker.part $marker
cat $marker`

// putBack runs beside the Box as root, since a nested container's files have uids of their own, and sees the work tree
// and the saved files alone.
func (d *Docker) putBack(ctx context.Context, w workTree) (string, error) {
	got, err := d.inspect(ctx, "container", []string{w.box})
	if err != nil {
		return "", err
	}
	if len(got) == 0 || got[0].mounted(goldenDir) == "" {
		return "", nil
	}
	k := keyOf(got[0].Config.Labels)
	out, err := d.keptRun(ctx, k, got[0].Config.Image,
		[]string{"-v", got[0].mounted(goldenDir) + ":/from:ro", "-v", d.name(k.Task, volWorkspace) + ":/to"}, putBackScript, d.uid(), w.dir)
	if err != nil {
		return "", fmt.Errorf("put back the saved files: %w", err)
	}
	return keptLine(out), nil
}

const keptNamed = 20

func keptLine(marker string) string {
	lines := strings.Split(strings.TrimRight(marker, "\n"), "\n")
	paths := lines[1:]
	if len(paths) == 0 {
		return ""
	}
	more := ""
	if n := len(paths) - keptNamed; n > 0 {
		paths, more = paths[:keptNamed], fmt.Sprintf(" and %d more, listed in .git/moor-kept", n)
	}
	return "moor: put back from setup at " + lines[0] + ", as this checkout had none: " + strings.Join(paths, ", ") + more
}

func (d *Docker) keptRun(ctx context.Context, k Key, image string, mounts []string, script string, args ...string) (string, error) {
	name := d.name(k.Task, "kept")
	if _, err := d.run(ctx, "rm", "-f", name); err != nil {
		return "", err
	}
	run := append(append([]string{"run", "--rm", "--name", name}, d.labels(k, "kept")...), mounts...)
	run = append(run, "--network", "none", "--user", "root", "-e", "HOME=/tmp", "--entrypoint", "bash", image, "-c", script, "bash")
	return d.run(ctx, append(run, args...)...)
}

// forgetScript removes what is this Box's alone, which every Box makes anew as it starts.
const forgetScript = `cd "$HOME/.ssh" && rm -f hostkey hostkey.pub session-env session-env.new maven-settings.xml authorized_keys /tmp/moor-setup.pid /tmp/moor-setup.pid.line`
