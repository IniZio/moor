package docker

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// execStart takes the first free number in the Box's exec directory by making its command file with noclobber, then
// starts the command as setupStart does: in the work tree, detached, outliving this exec. The command runs under setsid,
// so it leads a new process group, and its wrapper writes the group file, whole, with that group's id and the leader's
// start time, then its own id and start time, and prints it before it closes its output, which is when the
// substitution ends. So the group file is written before the number is printed, by the wrapper itself a moment after
// the command started, and a wrapper the start launched writes it even when the start is cut: see execStartGrace. The
// wrapper stays out of the group, so a kill of the group leaves it to write the rc file, whole, with the code wait
// gives, and it lives until that file is in place.
//
// A start with a token answers the number that token's file holds, and otherwise writes its own there before it starts
// the command, so a start cut in between is never run again. The flock covers the look and the write, so of two starts
// with one token the second finds the first's number. It ends with this shell, and is let go before the command starts.
const execStart = `set -u
dir=$1 cmd=$2 tree=${3:-} token=${4:-}
mkdir -p "$dir"
if [ -n "$token" ]; then
	exec 9>>"$dir/start.lock"
	flock -w 10 9 || { echo "cannot lock $dir/start.lock" >&2; exit 1; }
	if [ -s "$dir/$token.token" ]; then cat "$dir/$token.token"; exit 0; fi
fi
n=1
until (set -C; : >"$dir/$n.cmd") 2>/dev/null; do
	[ -e "$dir/$n.cmd" ] || { echo "cannot write $dir/$n.cmd" >&2; exit 1; }
	n=$((n + 1))
done
printf '%s\n' "$cmd" >"$dir/$n.cmd"
: >"$dir/$n.log"
sed -n 's/^oom_kill //p' /sys/fs/cgroup/work/memory.events >"$dir/$n.oom" 2>/dev/null
if [ -n "$token" ]; then
	echo "$n" >"$dir/$token.token" || exit 1
	exec 9>&-
fi
` + boxShellEnv + `
cd "/workspace/$tree"
group=$(nohup sh -c 'setsid "$4" -c "$1" >>"$2" 2>&1 </dev/null &
pg=$!
g=${3%.rc}.group
echo "$pg $(sed -n "s/.*) //p" "/proc/$pg/stat" | cut -d" " -f20) $$ $(sed -n "s/.*) //p" "/proc/$$/stat" | cut -d" " -f20)" >"$g.part"
mv "$g.part" "$g"
cat "$g"
exec >/dev/null
wait "$pg"
code=$?
sed -n "s/^oom_kill //p" /sys/fs/cgroup/work/memory.events >"${3%.rc}.oom-end" 2>/dev/null
echo $code >"$3.part"
mv "$3.part" "$3"' sh "$cmd" "$dir/$n.log" "$dir/$n.rc" "$session" 2>/dev/null </dev/null &)
[ -n "$group" ] || { echo "cannot start exec $n" >&2; exit 1; }
echo "$n"`

// execSignal sends signal $2 to the process group exec $1 recorded, unless the exec ended or the group's leader is not
// the process that started it. The group id must be a positive integer, so kill never reads it as an option or as -1.
const execSignal = `set -u
[ -e "$1.rc" ] && exit 0
read -r pg born _ <"$1.group" || { echo "exec $1 records no process group" >&2; exit 1; }
case $pg in ''|0*|*[!0-9]*) echo "exec $1 records process group '$pg', not a positive integer" >&2; exit 1 ;; esac
[ "$(sed -n 's/.*) //p' "/proc/$pg/stat" 2>/dev/null | cut -d' ' -f20)" = "$born" ] || exit 0
kill -s "$2" -- "-$pg" 2>/dev/null || [ ! -e "/proc/$pg" ]`

// execStartGrace, the 60 lookFn says, is how long after its command file was written a start's wrapper has to write the group file. The
// wrapper writes it a moment after it starts the command, and dies only with its Box, so an exec with neither group
// file nor rc file this long after is gone: its start was cut before it started a wrapper, or its Box went.
const execStartGrace = 60 * time.Second

// lookFn defines look, which prints none for exec $1 never started, else its exit code, running or gone, then its
// log's size. The code is read first, so the size of an ended exec is final. An exec with no rc file is gone when
// neither its wrapper nor its leader runs as the group file recorded them, with the same start time, so a pid a Box
// restart gave to another process never counts. Both are looked at before the rc file is read: the wrapper writes that
// file before it exits, so a wrapper found not running either wrote it, which the read then sees, or died without it. A
// command that just ended whose wrapper has not yet written its code is running. With no group file it is running
// until execStartGrace passed since its command file was written, and gone after; a group file an older wrapper wrote
// with no wrapper in it falls back to the leader alone, and one whose group is not a positive integer is refused, as a
// kill refuses it. A command that runs or ended ends the line with @ and the seconds it ran, from its command file's time
// to its rc file's, or to now while it runs. An rc file that holds no exit code prints unknown. An exec that ended 137
// while the kernel stopped a process of the group work for memory, as the counts its start and its wrapper read say, adds the limit of work.
const lookFn = `alive() {
	case $1 in ''|*[!0-9]*) return 1 ;; esac
	[ "$(sed -n 's/.*) //p' "/proc/$1/stat" 2>/dev/null | cut -d' ' -f20)" = "$2" ]
}
look() {
	[ -e "$1.cmd" ] || { echo none; return 0; }
	lost=running
	if [ -e "$1.rc" ]; then
		:
	elif read -r pg born wrapper wborn _ 2>/dev/null <"$1.group"; then
		case $pg in ''|0*|*[!0-9]*) echo "exec $1 records process group '$pg', not a positive integer" >&2; return 1 ;; esac
		alive "$wrapper" "$wborn" || alive "$pg" "$born" || lost=gone
	elif made=$(stat -c %Y "$1.cmd" 2>/dev/null) && [ $(($(date +%s) - made)) -gt 60 ]; then
		lost=gone
	fi
	if rc=$(cat "$1.rc" 2>/dev/null); then
		case $rc in ''|*[!0-9]*|????*) rc=unknown ;; esac
	else
		rc=$lost
	fi
	size=$(wc -c 2>/dev/null <"$1.log") || size=0
	mem=
	if [ "$rc" = 137 ] && [ -s "$1.oom" ] && [ "$(cat "$1.oom-end" 2>/dev/null || echo 0)" -gt "$(cat "$1.oom")" ]; then
		mem=" $(cat /sys/fs/cgroup/work/memory.max)"
	fi
	ran=
	if [ "$lost" = running ] && from=$(stat -c %Y "$1.cmd" 2>/dev/null); then
		if [ -e "$1.rc" ]; then to=$(stat -c %Y "$1.rc" 2>/dev/null) || to=$from; else to=$(date +%s); fi
		[ "$to" -ge "$from" ] && ran=" @$((to - from))"
	fi
	echo "$rc $size$mem$ran"
}
`

// execLook prints how exec $1 stands, as look does.
const execLook = "set -u\n" + lookFn + `look "$1"`

// execLooks prints a line for each exec in directory $1, its number then how it stands as look prints it, or refused
// when look refuses it. A file whose name is no exec number is passed over. With numbers after the directory it looks at
// those execs alone, so an exec nobody asked after costs nothing however many there are; one with no command file is
// left out.
const execLooks = "set -u\n" + lookFn + `cd "$1" 2>/dev/null || exit 0
shift
[ $# -gt 0 ] || set -- *.cmd
for f; do
	n=${f%.cmd}
	case $n in ''|0*|*[!0-9]*) continue ;; esac
	[ -e "$n.cmd" ] || continue
	printf '%s ' "$n"
	look "$n" 2>/dev/null || echo refused
done
exit 0`

const execRead = `tail -c +"$(($2 + 1))" "$1.log" | head -c "$3"`

// StartExec starts command in the task's Box n, in the work tree at /workspace/<tree>, and gives its number, or
// that of the exec token already started. See domain.Exec for its files.
func (d *Docker) StartExec(ctx context.Context, t domain.TaskID, n domain.BoxName, tree, command, token string) (int, error) {
	if err := checkTask(t); err != nil {
		return 0, err
	}
	out, err := d.boxScript(ctx, d.name(t, n.Part()), execStart, domain.ExecDir(n), command, tree, token)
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
// memory the Box's commands may use when the kernel stopped the exec for using it all, 0 otherwise. Ran is how long the
// command ran by the times of its own files, 0 when they do not say.
type ExecLook struct {
	State  domain.ExecState
	Code   int
	Bytes  int64
	Memory int64
	Ran    time.Duration
}

func (d *Docker) LookExec(ctx context.Context, t domain.TaskID, n domain.BoxName, num int) (ExecLook, error) {
	if err := checkTask(t); err != nil {
		return ExecLook{}, err
	}
	out, err := d.boxScript(ctx, d.name(t, n.Part()), execLook, execBase(n, num))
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
	f, ran, ok := ranOf(f)
	if !ok {
		return ExecLook{}, false
	}
	if len(f) == 1 && f[0] == "none" {
		return ExecLook{}, true
	}
	if len(f) != 2 && len(f) != 3 {
		return ExecLook{}, false
	}
	look := ExecLook{Ran: ran}
	var errs [3]error
	look.Bytes, errs[0] = strconv.ParseInt(f[1], 10, 64)
	switch f[0] {
	case "running":
		look.State = domain.ExecRunning
	case "gone":
		look.State = domain.ExecGone
	case "unknown":
		look.State, look.Code = domain.ExecEnded, domain.ExecCodeUnknown
	default:
		look.State = domain.ExecEnded
		look.Code, errs[1] = strconv.Atoi(f[0])
	}
	if len(f) == 3 {
		look.Memory, errs[2] = strconv.ParseInt(f[2], 10, 64)
	}
	return look, errs == [3]error{}
}

// ranOf splits the seconds a look ends with, as @ and a number, from its other fields.
func ranOf(f []string) ([]string, time.Duration, bool) {
	last := len(f) - 1
	if last < 1 || !strings.HasPrefix(f[last], "@") {
		return f, 0, true
	}
	secs, err := strconv.ParseInt(f[last][1:], 10, 64)
	return f[:last], time.Duration(secs) * time.Second, err == nil && secs >= 0
}

// LookExecs gives how the execs of the Box named in only stand, by number, in one look, or every exec with none named.
// An exec the look refused is left out. See execLooks.
func (d *Docker) LookExecs(ctx context.Context, t domain.TaskID, n domain.BoxName, only ...int) (map[int]ExecLook, error) {
	if err := checkTask(t); err != nil {
		return nil, err
	}
	args := []string{domain.ExecDir(n)}
	for _, num := range only {
		args = append(args, strconv.Itoa(num))
	}
	out, err := d.boxScript(ctx, d.name(t, n.Part()), execLooks, args...)
	if err != nil {
		return nil, fmt.Errorf("look at the execs: %w", err)
	}
	return looksOf(out), nil
}

// looksOf reads what execLooks printed: a line per exec, its number then how lookOf reads it. A line that does not
// read is left out.
func looksOf(out string) map[int]ExecLook {
	got := map[int]ExecLook{}
	for line := range strings.Lines(out) {
		num, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		n, err := strconv.Atoi(num)
		look, ok := lookOf(rest)
		if err == nil && ok {
			got[n] = look
		}
	}
	return got
}

// ReadExec gives at most size bytes of exec num's log from off.
func (d *Docker) ReadExec(ctx context.Context, t domain.TaskID, n domain.BoxName, num int, off, size int64) (string, error) {
	if err := checkTask(t); err != nil {
		return "", err
	}
	out, err := d.boxOutput(ctx, d.name(t, n.Part()), execRead, execBase(n, num), strconv.FormatInt(off, 10), strconv.FormatInt(size, 10))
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
	if _, err := d.boxScript(ctx, d.name(t, n.Part()), execSignal, execBase(n, num), name); err != nil {
		return fmt.Errorf("signal exec %d: %w", num, err)
	}
	return nil
}

// execBase is the path of exec num's files without their extension.
func execBase(n domain.BoxName, num int) string { return domain.ExecDir(n) + "/" + strconv.Itoa(num) }
