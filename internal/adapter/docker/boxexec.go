package docker

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"syscall"

	"github.com/IniZio/moor/internal/domain"
)

// execStart takes the first free number in the Box's exec directory by making its command file with noclobber, then
// starts the command as setupStart does: in the work tree, detached, outliving this exec. The command runs under setsid,
// so it leads a new process group, and its wrapper prints that group's id and the leader's start time, then its own id
// and start time, before it closes its output, which is when the substitution ends; the group file is written before
// the number is printed. The wrapper stays out of the group, so a kill of the group leaves it to write the rc file,
// whole, with the code wait gives, and it lives until that file is in place.
const execStart = `set -u
dir=$1 cmd=$2 tree=${3:-}
mkdir -p "$dir"
n=1
until (set -C; : >"$dir/$n.cmd") 2>/dev/null; do
	[ -e "$dir/$n.cmd" ] || { echo "cannot write $dir/$n.cmd" >&2; exit 1; }
	n=$((n + 1))
done
printf '%s\n' "$cmd" >"$dir/$n.cmd"
: >"$dir/$n.log"
sed -n 's/^oom_kill //p' /sys/fs/cgroup/work/memory.events >"$dir/$n.oom" 2>/dev/null
` + boxShellEnv + `
cd "/workspace/$tree"
group=$(nohup sh -c 'setsid "$4" -c "$1" >>"$2" 2>&1 </dev/null &
pg=$!
echo "$pg $(sed -n "s/.*) //p" "/proc/$pg/stat" | cut -d" " -f20) $$ $(sed -n "s/.*) //p" "/proc/$$/stat" | cut -d" " -f20)"
exec >/dev/null
wait "$pg"
code=$?
sed -n "s/^oom_kill //p" /sys/fs/cgroup/work/memory.events >"${3%.rc}.oom-end" 2>/dev/null
echo $code >"$3.part"
mv "$3.part" "$3"' sh "$cmd" "$dir/$n.log" "$dir/$n.rc" "$session" 2>/dev/null </dev/null &)
[ -n "$group" ] || { echo "cannot start exec $n" >&2; exit 1; }
printf '%s\n' "$group" >"$dir/$n.group"
echo "$n"`

// execSignal sends signal $2 to the process group exec $1 recorded, unless the exec ended or the group's leader is not
// the process that started it. The group id must be a positive integer, so kill never reads it as an option or as -1.
const execSignal = `set -u
[ -e "$1.rc" ] && exit 0
read -r pg born _ <"$1.group" || { echo "exec $1 records no process group" >&2; exit 1; }
case $pg in ''|0*|*[!0-9]*) echo "exec $1 records process group '$pg', not a positive integer" >&2; exit 1 ;; esac
[ "$(sed -n 's/.*) //p' "/proc/$pg/stat" 2>/dev/null | cut -d' ' -f20)" = "$born" ] || exit 0
kill -s "$2" -- "-$pg" 2>/dev/null || [ ! -e "/proc/$pg" ]`

// execLook prints none for an exec never started, else its exit code, running or gone, then its log's size. The code is
// read first, so the size of an ended exec is final. An exec with no rc file is gone when neither its wrapper nor its
// leader runs as the group file recorded them, with the same start time, so a pid a Box restart gave to another process
// never counts. Both are looked at before the rc file is read: the wrapper writes that file before it exits, so a
// wrapper found not running either wrote it, which the read then sees, or died without it. A command that just ended
// whose wrapper has not yet written its code is running. A group file not yet written, or one an older wrapper wrote
// with no wrapper in it, falls back to running and to the leader alone; one whose group is not a positive integer is
// refused, as a kill refuses it. An exec that ended 137 while the kernel stopped a process of the group work for memory,
// as the counts its start and its wrapper read say, adds the limit of work.
const execLook = `set -u
[ -e "$1.cmd" ] || { echo none; exit 0; }
alive() {
	case $1 in ''|*[!0-9]*) return 1 ;; esac
	[ "$(sed -n 's/.*) //p' "/proc/$1/stat" 2>/dev/null | cut -d' ' -f20)" = "$2" ]
}
lost=running
if [ ! -e "$1.rc" ] && read -r pg born wrapper wborn _ <"$1.group" 2>/dev/null; then
	case $pg in ''|0*|*[!0-9]*) echo "exec $1 records process group '$pg', not a positive integer" >&2; exit 1 ;; esac
	alive "$wrapper" "$wborn" || alive "$pg" "$born" || lost=gone
fi
rc=$(cat "$1.rc" 2>/dev/null) || rc=$lost
mem=
if [ "$rc" = 137 ] && [ -s "$1.oom" ] && [ "$(cat "$1.oom-end" 2>/dev/null || echo 0)" -gt "$(cat "$1.oom")" ]; then
	mem=" $(cat /sys/fs/cgroup/work/memory.max)"
fi
echo "$rc $(wc -c <"$1.log")$mem"`

// execsLeft prints the number of each exec in directory $1 with a command file and no rc file.
const execsLeft = `cd "$1" 2>/dev/null || exit 0
for f in *.cmd; do
	n=${f%.cmd}
	[ -e "$f" ] && [ ! -e "$n.rc" ] && echo "$n"
done
exit 0`

const execRead = `tail -c +"$(($2 + 1))" "$1.log" | head -c "$3"`

// StartExec starts command in the task's Box n, in the work tree at /workspace/<tree>, and gives its number. See
// domain.Exec for its files.
func (d *Docker) StartExec(ctx context.Context, t domain.TaskID, n domain.BoxName, tree, command string) (int, error) {
	if err := checkTask(t); err != nil {
		return 0, err
	}
	out, err := boxScript(ctx, d.name(t, n.Part()), execStart, domain.ExecDir(n), command, tree)
	if err != nil {
		return 0, fmt.Errorf("start the exec: %w", err)
	}
	num, err := strconv.Atoi(out)
	if err != nil {
		return 0, fmt.Errorf("start the exec: read its number from %q", out)
	}
	return num, nil
}

// ExecLook is how exec n of a Box stands, with Code its exit code once it ended, and Bytes its log's size. Memory is the
// memory the Box's commands may use when the kernel stopped the exec for using it all, 0 otherwise.
type ExecLook struct {
	State  domain.ExecState
	Code   int
	Bytes  int64
	Memory int64
}

func (d *Docker) LookExec(ctx context.Context, t domain.TaskID, n domain.BoxName, num int) (ExecLook, error) {
	if err := checkTask(t); err != nil {
		return ExecLook{}, err
	}
	out, err := boxScript(ctx, d.name(t, n.Part()), execLook, execBase(n, num))
	if err != nil {
		return ExecLook{}, fmt.Errorf("look at exec %d: %w", num, err)
	}
	look, ok := lookOf(out)
	if !ok {
		return ExecLook{}, fmt.Errorf("look at exec %d: unreadable %q", num, out)
	}
	return look, nil
}

// lookOf reads what execLook printed: none, or the state or exit code, the log's size and, for an exec stopped for
// memory, its commands' limit.
func lookOf(out string) (ExecLook, bool) {
	f := strings.Fields(out)
	if len(f) == 1 && f[0] == "none" {
		return ExecLook{}, true
	}
	if len(f) != 2 && len(f) != 3 {
		return ExecLook{}, false
	}
	var look ExecLook
	var errs [3]error
	look.Bytes, errs[0] = strconv.ParseInt(f[1], 10, 64)
	switch f[0] {
	case "running":
		look.State = domain.ExecRunning
	case "gone":
		look.State = domain.ExecGone
	default:
		look.State = domain.ExecEnded
		look.Code, errs[1] = strconv.Atoi(f[0])
	}
	if len(f) == 3 {
		look.Memory, errs[2] = strconv.ParseInt(f[2], 10, 64)
	}
	return look, errs == [3]error{}
}

// RunningExecs gives the numbers of the Box's execs that wrote no exit code, which may still run. See execsLeft.
func (d *Docker) RunningExecs(ctx context.Context, t domain.TaskID, n domain.BoxName) ([]int, error) {
	if err := checkTask(t); err != nil {
		return nil, err
	}
	out, err := boxScript(ctx, d.name(t, n.Part()), execsLeft, domain.ExecDir(n))
	if err != nil {
		return nil, fmt.Errorf("list the execs: %w", err)
	}
	return execNumbers(out)
}

func execNumbers(out string) ([]int, error) {
	var got []int
	for _, f := range strings.Fields(out) {
		num, err := strconv.Atoi(f)
		if err != nil {
			return nil, fmt.Errorf("list the execs: unreadable %q", f)
		}
		got = append(got, num)
	}
	return got, nil
}

// ReadExec gives at most size bytes of exec num's log from off.
func (d *Docker) ReadExec(ctx context.Context, t domain.TaskID, n domain.BoxName, num int, off, size int64) (string, error) {
	if err := checkTask(t); err != nil {
		return "", err
	}
	out, err := boxOutput(ctx, d.name(t, n.Part()), execRead, execBase(n, num), strconv.FormatInt(off, 10), strconv.FormatInt(size, 10))
	if err != nil {
		return "", fmt.Errorf("read the log of exec %d: %w", num, err)
	}
	return out, nil
}

var signalNames = map[syscall.Signal]string{syscall.SIGTERM: "TERM", syscall.SIGKILL: "KILL"}

// SignalExec sends sig, SIGTERM or SIGKILL, to every process exec num started. See execSignal.
func (d *Docker) SignalExec(ctx context.Context, t domain.TaskID, n domain.BoxName, num int, sig syscall.Signal) error {
	if err := checkTask(t); err != nil {
		return err
	}
	name, ok := signalNames[sig]
	if !ok {
		return fmt.Errorf("signal exec %d: %v is not a signal an exec is stopped with", num, sig)
	}
	if _, err := boxScript(ctx, d.name(t, n.Part()), execSignal, execBase(n, num), name); err != nil {
		return fmt.Errorf("signal exec %d: %w", num, err)
	}
	return nil
}

// execBase is the path of exec num's files without their extension.
func execBase(n domain.BoxName, num int) string { return domain.ExecDir(n) + "/" + strconv.Itoa(num) }
