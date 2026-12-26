package docker

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// boxReserve is the memory of a Box its own Docker, sshd and entry processes keep: every command runs in the child group
// work, limited to the Box's memory less this, so a command that runs out of memory is chosen among commands alone. A
// build of a 3.7 GB image and a compose up of 12 services charged sys at most 334 MiB it could not reclaim: 136 MiB
// anonymous and 198 MiB kernel memory. 512 MiB leaves half as much again. guardFloor is the smallest Box limit that gets
// the split, as a smaller one leaves its commands too little.
const (
	boxReserve = 512 << 20
	guardFloor = 1 << 30
)

// IntoWork moves the shell that runs it into the Box's group work, through the writable view of the Box's group the
// entry script mounts for its Docker. A Box without the split, or from an image older than it, has no such file, and
// the shell stays where it is.
const IntoWork = `w=/proc/$(cat /run/user/$(id -u)/docker.pid 2>/dev/null)/root/sys/fs/cgroup/work/cgroup.procs; [ ! -w "$w" ] || echo $$ >"$w"`

// guardSplit runs as root in the Box. It mounts the Box's group in a user, cgroup and mount namespace of its own,
// moves every process to sys, or to work when its oom_score_adj is 800 or more as every command's is, turns on the
// memory controller and limits work. Root of the group stays empty, so a docker exec lands in sys. The Box user may
// write the root's and work's process lists, which a move into work needs. It cannot write sys's list or work's limit,
// and the root takes no process once its controller is on, so a command cannot leave work.
// A watcher takes the split down again unless the runner, with a docker exec as the Box user, confirms it within
// guardWait: a runc that refuses exec into a group with a controller on gets its Box back as it was.
const guardSplit = `set -u
[ -f /sys/fs/cgroup/cgroup.controllers ] || { echo v1; exit 0; }
max=$(cat /sys/fs/cgroup/memory.max)
[ "$max" != max ] || { echo nolimit; exit 0; }
[ "$max" -ge "$2" ] || { echo "small $max"; exit 0; }
[ ! -d /sys/fs/cgroup/work ] || { echo split; exit 0; }
err=$(unshare -U --map-users=0:0:$(($1 + 1)) --map-groups=0:0:$(($1 + 1)) -C -m --propagation private sh -c '
set -eu
mount -t cgroup2 none /sys/fs/cgroup
cd /sys/fs/cgroup
mkdir sys work
for i in 1 2 3 4 5; do
	for p in $(cat cgroup.procs); do
		g=sys
		[ "$(cat /proc/$p/oom_score_adj 2>/dev/null || echo 0)" -lt 800 ] || g=work
		echo $p >$g/cgroup.procs 2>/dev/null || :
	done
	! echo +memory >cgroup.subtree_control 2>/dev/null || break
done
echo $(($(cat memory.max) - $3)) >work/memory.max
chown $1:$1 cgroup.procs work work/cgroup.procs
ok=/run/user/$1/memory-guard-ok
setsid sh -c "sleep $4; [ -e $ok ] || { echo -memory >cgroup.subtree_control; for p in \$(cat sys/cgroup.procs work/cgroup.procs); do echo \$p >cgroup.procs; done; rmdir sys work; }" </dev/null >/dev/null 2>&1 &
echo $! >/run/user/$1/memory-guard-watcher
' sh "$1" "$2" "$3" "$4" 2>&1 >/dev/null) && { echo split; exit 0; }
echo "failed $(printf %s "$err" | tail -n 1)"`

// guardConfirm runs as the Box user. It confirms the split to its watcher, checks that commands can move into work
// through the view the entry script mounts, and prints the Box's limit and work's.
const guardConfirm = `set -eu
: >/run/user/$(id -u)/memory-guard-ok
m=/proc/$(cat /run/user/$(id -u)/docker.pid)/root/sys/fs/cgroup
[ -w $m/work/cgroup.procs ] || { echo old; exit 0; }
echo "on $(cat $m/memory.max) $(cat $m/work/memory.max)"`

// guardDone ends the watcher of a split the runner confirmed, which leads its own process group.
const guardDone = `kill -- -"$(cat /run/user/$1/memory-guard-watcher)" 2>/dev/null || :`

// guardWait is how long the split stands unconfirmed before its watcher takes it down.
var guardWait = 20 * time.Second

// Guard is how the memory guard of one Box stands: on with the Box's limit and the part of it commands get, or off and why.
type Guard struct {
	On        bool
	Box, Work int64
	Why       string
}

// Note is the sentence the task's Box row shows.
func (g Guard) Note() string {
	if g.On {
		return fmt.Sprintf("on: commands may use %s of the Box's %s, so one that runs out of memory stops alone and the Box keeps running",
			domain.Size(g.Work), domain.Size(g.Box))
	}
	return "off on this machine, as " + g.Why + ". A command that runs out of memory may stop the whole Box"
}

// guardOf reads what guardSplit, then guardConfirm, printed.
func guardOf(split, confirm string) Guard {
	word, rest, _ := strings.Cut(strings.TrimSpace(split), " ")
	switch word {
	case "v1":
		return Guard{Why: "it runs cgroup v1, which cannot split a Box's memory"}
	case "nolimit":
		return Guard{Why: "the Box has no memory limit"}
	case "small":
		n, _ := strconv.ParseInt(rest, 10, 64)
		return Guard{Why: "the Box's limit of " + domain.Size(n) + " is under " + domain.Size(guardFloor)}
	case "failed":
		return Guard{Why: "the Box's memory groups could not be made: " + rest}
	case "split":
		return confirmed(confirm)
	}
	return Guard{Why: "the split printed " + strconv.Quote(split)}
}

func confirmed(out string) Guard {
	f := strings.Fields(out)
	if len(f) == 3 && f[0] == "on" {
		box, berr := strconv.ParseInt(f[1], 10, 64)
		work, werr := strconv.ParseInt(f[2], 10, 64)
		if berr == nil && werr == nil {
			return Guard{On: true, Box: box, Work: work}
		}
	}
	if len(f) == 1 && f[0] == "old" {
		return Guard{Why: "the Box image is older than the memory guard"}
	}
	return Guard{Why: "the limit of its commands could not be set: " + strings.TrimSpace(out)}
}

// guardBox splits the memory of the running Box name, or says why it could not. It never fails the Box's start: a
// split that docker exec cannot live with is taken down by its watcher, and the Box runs as it did before the guard.
func (d *Docker) guardBox(ctx context.Context, name string) Guard {
	split, err := d.run(ctx, "exec", "-u", "0", name, "sh", "-c", guardSplit, "sh", BoxUID, strconv.Itoa(guardFloor),
		strconv.Itoa(boxReserve), strconv.Itoa(int(guardWait.Seconds())))
	if err != nil {
		return Guard{Why: "the split could not run: " + lastLines(err.Error(), 1)}
	}
	if strings.TrimSpace(split) != "split" {
		return guardOf(split, "")
	}
	out, err := d.run(ctx, "exec", "-u", BoxUID, name, "sh", "-c", guardConfirm)
	if err == nil {
		_, _ = d.run(ctx, "exec", "-u", "0", name, "sh", "-c", guardDone, "sh", BoxUID)
		return guardOf(split, out)
	}
	select {
	case <-time.After(guardWait + 2*time.Second):
	case <-ctx.Done():
	}
	return Guard{Why: "docker exec failed once the Box's memory was split, so the split was taken down: " + lastLines(err.Error(), 1)}
}
