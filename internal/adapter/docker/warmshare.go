package docker

import (
	"context"
	"fmt"
	"strings"
)

// A Box from a warm state reads the saved image layers and blobs where they are, through symbolic links into the golden
// volume mounted at goldenDir. Its own volume holds the rest: volumes, metadata and the snapshots still written to.
const (
	goldenDir = "/golden"
	// labelWarmActive, on a warm image, lists the snapshots its containerd still wrote to when the state was saved.
	labelWarmActive = "moor.warm.active"
	// labelGolden and labelGoldenActive, on a Box's Docker volume, name the golden volume its links point into and that
	// state's active snapshots. The volume outlives its Box, and a Box made again may be given another warm state.
	labelGolden       = "moor.golden"
	labelGoldenActive = "moor.golden.active"
)

// activeScript skips a snapshot that went between the listing and its look: it needs no copy.
const activeScript = `set -eu
run=/run/user/$(id -u)
c() { nsenter -U -m --preserve-credentials -t "$(cat $run/docker.pid)" ctr -a $run/docker/containerd/containerd.sock "$@"; }
spaces=$(c namespaces ls -q)
for ns in $spaces; do
	s="-n $ns snapshots --snapshotter overlayfs"
	list=$(c $s ls)
	for key in $(echo "$list" | awk '$NF == "Active" {print $1}'); do
		if ! mount=$(c $s mounts /x "$key"); then
			if c $s info "$key" >/dev/null 2>&1; then exit 1; fi
			continue
		fi
		n=$(echo "$mount" | sed -n -e 's#.*upperdir=[^,]*/snapshots/\([0-9]*\)/fs.*#\1#p' -e 's#^mount -t bind .*/snapshots/\([0-9]*\)/fs .*#\1#p')
		[ -n "$n" ] || { echo "no directory for snapshot $key in: $mount" >&2; exit 1; }
		echo "$n"
	done
done`

func (d *Docker) activeSnapshots(ctx context.Context, box string) (string, error) {
	out, err := d.boxScript(ctx, box, activeScript)
	if err != nil {
		return "", fmt.Errorf("list the snapshots in use: %w", err)
	}
	return strings.Join(strings.Fields(out), " "), nil
}

// shareScript fills a Box's Docker volume from the golden one. The marker comes last and the Box starts after it, so a
// volume without it holds only what a run cut short left.
const shareScript = `set -euo pipefail
[ ! -e /to/.moor-golden ] || exit 0
find /to -mindepth 1 -delete
cd ` + goldenDir + `
snaps=./containerd/daemon/io.containerd.snapshotter.v1.overlayfs/snapshots
blobs=./containerd/daemon/io.containerd.content.v1.content/blobs/sha256
shared=$(mktemp)
for dir in $snaps $blobs; do
	[ $dir = $snaps ] || [ -d $dir ] || continue
	find $dir -mindepth 1 -maxdepth 1 | { grep -vxFf <(printf "$snaps/%s\n" $1) || [ $? = 1 ]; } >>$shared
done
keep="` + tarKeep + `"
tar $keep --anchored --no-wildcards -X $shared --exclude=./volumes --exclude=./` + keptDir + ` -cSf - . | tar $keep -xpf - -C /to
cp -a volumes /to/
for dir in $snaps $blobs; do
	sed -n "s#^\.\(${dir#.}/\)#` + goldenDir + `\1#p" $shared | xargs -r ln -s -t /to/$dir
done
touch /to/.moor-golden`

// sharedData gives the golden volume the Box must mount: the one its Docker volume was made from, not the spec's.
func (d *Docker) sharedData(ctx context.Context, l layout) (string, error) {
	if l.spec.golden != "" {
		return "", nil
	}
	k, part := l.spec.Key, boxVolume(volBoxDocker, l.spec.box())
	own := d.name(k.Task, part)
	from, err := d.goldenLabels(ctx, l)
	if err != nil {
		return "", err
	}
	if _, err := d.run(ctx, append(append(append([]string{"volume", "create"}, d.labels(k, part)...), from...), own)...); err != nil {
		return "", err
	}
	got, err := d.inspect(ctx, "volume", []string{own})
	if err != nil {
		return "", err
	}
	golden := got[0].Labels[labelGolden]
	if golden == "" {
		return "", d.copyGolden(ctx, l)
	}
	if _, err := d.run(ctx, "volume", "inspect", "--format", "{{.Name}}", golden); err != nil {
		return "", fmt.Errorf("docker: the saved image layers this Box reads are not on this host: %w", err)
	}
	return golden, d.fill(ctx, l, golden+":"+goldenDir+":ro", shareScript, got[0].Labels[labelGoldenActive])
}

// goldenLabels are none for a state saved before its active snapshots were listed, so its data is copied whole.
func (d *Docker) goldenLabels(ctx context.Context, l layout) ([]string, error) {
	w := l.spec.Warm
	if w == nil || w.Volume == "" {
		return nil, nil
	}
	got, err := d.inspect(ctx, "image", []string{w.Image})
	if err != nil {
		return nil, err
	}
	active, ok := got[0].Config.Labels[labelWarmActive]
	if !ok {
		return nil, nil
	}
	return []string{"--label", labelGolden + "=" + w.Volume, "--label", labelGoldenActive + "=" + active}, nil
}

func (d *Docker) goldenShared(ctx context.Context, volume string) (bool, error) {
	names, err := d.lines(ctx, "volume", "ls", "-q", "--filter", "label="+labelGolden+"="+volume)
	return len(names) > 0, err
}
