package docker

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// execStart takes the first free number in the Box's exec directory by making its command file with noclobber, then
// starts the command as setupStart does: in the work tree, detached, outliving this exec. The rc file lands whole.
const execStart = `set -u
dir=$1 cmd=$2
mkdir -p "$dir"
n=1
until (set -C; : >"$dir/$n.cmd") 2>/dev/null; do
	[ -e "$dir/$n.cmd" ] || { echo "cannot write $dir/$n.cmd" >&2; exit 1; }
	n=$((n + 1))
done
printf '%s\n' "$cmd" >"$dir/$n.cmd"
: >"$dir/$n.log"
` + boxShellEnv + `
cd /workspace
nohup sh -c 'bash -c "$1" >>"$2" 2>&1 </dev/null; echo $? >"$3.part"; mv "$3.part" "$3"' sh "$cmd" "$dir/$n.log" "$dir/$n.rc" >/dev/null 2>&1 </dev/null &
echo "$n"`

// execLook prints none for an exec never started, else its exit code or running, then its log's size. The code is read
// first, so the size of an ended exec is final.
const execLook = `set -u
[ -e "$1.cmd" ] || { echo none; exit 0; }
rc=$(cat "$1.rc" 2>/dev/null) || rc=running
echo "$rc $(wc -c <"$1.log")"`

const execRead = `tail -c +"$(($2 + 1))" "$1.log" | head -c "$3"`

// StartExec starts command in the task's Box n and gives its number. See domain.Exec for its files.
func (d *Docker) StartExec(ctx context.Context, t domain.TaskID, n domain.BoxName, command string) (int, error) {
	if err := checkTask(t); err != nil {
		return 0, err
	}
	out, err := boxScript(ctx, d.name(t, n.Part()), execStart, domain.ExecDir(n), command)
	if err != nil {
		return 0, fmt.Errorf("start the exec: %w", err)
	}
	num, err := strconv.Atoi(out)
	if err != nil {
		return 0, fmt.Errorf("start the exec: read its number from %q", out)
	}
	return num, nil
}

// ExecLook is how exec n of a Box stands: Known once it started, Ended with Code once it ended, and Bytes its log's size.
type ExecLook struct {
	Known, Ended bool
	Code         int
	Bytes        int64
}

func (d *Docker) LookExec(ctx context.Context, t domain.TaskID, n domain.BoxName, num int) (ExecLook, error) {
	if err := checkTask(t); err != nil {
		return ExecLook{}, err
	}
	out, err := boxScript(ctx, d.name(t, n.Part()), execLook, execBase(n, num))
	if err != nil {
		return ExecLook{}, fmt.Errorf("look at exec %d: %w", num, err)
	}
	f := strings.Fields(out)
	if len(f) == 1 && f[0] == "none" {
		return ExecLook{}, nil
	}
	look := ExecLook{Known: true, Ended: len(f) == 2 && f[0] != "running"}
	var codeErr, sizeErr error
	if len(f) == 2 {
		look.Bytes, sizeErr = strconv.ParseInt(f[1], 10, 64)
		if look.Ended {
			look.Code, codeErr = strconv.Atoi(f[0])
		}
	}
	if len(f) != 2 || codeErr != nil || sizeErr != nil {
		return ExecLook{}, fmt.Errorf("look at exec %d: unreadable %q", num, out)
	}
	return look, nil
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

// execBase is the path of exec num's files without their extension.
func execBase(n domain.BoxName, num int) string { return domain.ExecDir(n) + "/" + strconv.Itoa(num) }
