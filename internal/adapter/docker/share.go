package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// refusedExit is a share script refusing with its reason, and timedOutExit timeout ending it at its deadline.
const (
	refusedExit  = 3
	timedOutExit = 124
)

// shareList prints the folder the files' paths start from, then each regular file as its size, sha256 and path,
// each record ended by a NUL. A symbolic link is not followed below the path, and the path must resolve below /share.
// Before it hashes a file it refuses a folder of more than $2 files, listing no further, and a file over $3 bytes.
const shareList = `p=$(realpath -e -- "$1" 2>/dev/null) || { echo "there is nothing at $1 on the desk" >&2; exit 3; }
case $p in /share/?*) ;; *) echo "$1 is not below /share, the folder the desk shares with its Boxes" >&2; exit 3 ;; esac
if [ -d "$p" ]; then
  dir=$p; cd "$p" && mapfile -d '' recs < <(find . -type f -printf '%s %P\0' | head -z -n $(($2 + 1)))
elif [ -f "$p" ]; then
  dir=${p%/*}; cd "$dir" && recs=("$(stat -c %s -- "${p##*/}") ${p##*/}")
else
  echo "$1 is no regular file or folder" >&2; exit 3
fi
[ ${#recs[@]} -le "$2" ] || { echo "$1 holds more than $2 files, the most one publish takes" >&2; exit 3; }
for r in "${recs[@]}"; do
  [ "${r%% *}" -le "$3" ] || { echo "${r#* } is ${r%% *} bytes, over the $3 bytes (5 GiB) one published file may be" >&2; exit 3; }
done
printf '%s\0' "$dir"
for r in "${recs[@]}"; do printf '%s %s %s\0' "${r%% *}" "$(sha256sum < "${r#* }" | cut -c1-64)" "${r#* }"; done`

const shareRead = `p=$(realpath -e -- "$1" 2>/dev/null) && [ -f "$p" ] && case $p in /share/?*) exec cat -- "$p" ;; esac
echo "$1 is no file below /share" >&2; exit 3`

// SharedFile is a regular file on a desk's share: its path from the folder listed, its size and its sha256 in hex.
type SharedFile struct {
	Path   string
	Size   int64
	SHA256 string
}

// ShareFiles lists the regular files at path on the task's desk share: the file itself, or each below the folder. It
// gives the folder their paths start from.
func (d *Docker) ShareFiles(ctx context.Context, t domain.TaskID, path string) (string, []SharedFile, error) {
	if err := checkTask(t); err != nil {
		return "", nil, err
	}
	var out, errOut bytes.Buffer
	cmd := d.onDesk(ctx, t, shareList, path, strconv.Itoa(domain.MaxResultFiles), strconv.Itoa(domain.MaxResultFileBytes))
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := shareError(ctx, cmd.Run(), errOut.String()); err != nil {
		return "", nil, fmt.Errorf("list %s on the desk: %w", path, err)
	}
	records := strings.Split(strings.TrimSuffix(out.String(), "\x00"), "\x00")
	files, err := sharedFiles(records[1:])
	if err != nil {
		return "", nil, fmt.Errorf("list %s on the desk: %w", path, err)
	}
	return records[0], files, nil
}

// sharedFiles reads the records a listing script printed: each a size, a sha256 and a path.
func sharedFiles(records []string) ([]SharedFile, error) {
	files := []SharedFile{}
	for _, rec := range records {
		size, rest, _ := strings.Cut(rec, " ")
		sum, rel, _ := strings.Cut(rest, " ")
		n, err := strconv.ParseInt(size, 10, 64)
		if err != nil || len(sum) != 64 || rel == "" {
			return nil, fmt.Errorf("unreadable %q", rec)
		}
		files = append(files, SharedFile{Path: rel, Size: n, SHA256: sum})
	}
	return files, nil
}

// shareClear removes every entry of /share but the folder $1.
const shareClear = `cd /share && find . -mindepth 1 -maxdepth 1 ! -name "$1" -exec rm -rf -- {} +`

// ClearShare empties the share of the task's Boxes, as its main Box mounts it, keeping the records of their commands.
func (d *Docker) ClearShare(ctx context.Context, t domain.TaskID) error {
	if err := checkTask(t); err != nil {
		return err
	}
	keep := path.Base(path.Dir(domain.ExecDir(domain.MainBox)))
	_, err := d.run(ctx, "exec", "-u", "0", d.name(t, domain.MainBox.Part()), "sh", "-c", shareClear, "sh", keep)
	return err
}

// OpenShare streams the file at path below /share on the task's desk. Close says how the read ended.
func (d *Docker) OpenShare(ctx context.Context, t domain.TaskID, path string) (io.ReadCloser, error) {
	if err := checkTask(t); err != nil {
		return nil, err
	}
	return d.openOnDesk(ctx, t, path, shareRead, path)
}

// openOnDesk streams what script prints on the task's desk, the file at path.
func (d *Docker) openOnDesk(ctx context.Context, t domain.TaskID, path, script string, args ...string) (io.ReadCloser, error) {
	cmd := d.onDesk(ctx, t, script, args...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("read %s on the desk: %w", path, err)
	}
	r := &shareReader{ReadCloser: out, ctx: ctx, cmd: cmd, path: path}
	cmd.Stderr = &r.errOut
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("read %s on the desk: %w", path, err)
	}
	return r, nil
}

type shareReader struct {
	io.ReadCloser
	ctx    context.Context
	cmd    *exec.Cmd
	path   string
	errOut bytes.Buffer
	once   sync.Once
	err    error
}

func (r *shareReader) Close() error {
	r.once.Do(func() {
		_, _ = io.Copy(io.Discard, r.ReadCloser)
		if err := shareError(r.ctx, r.cmd.Wait(), r.errOut.String()); err != nil {
			r.err = fmt.Errorf("read %s on the desk: %w", r.path, err)
		}
	})
	return r.err
}

// onDesk runs script in bash on the task's desk as the desk's user. When ctx has a deadline the script ends at it on
// the desk too, with its every process, not only the docker exec that started it.
func (d *Docker) onDesk(ctx context.Context, t domain.TaskID, script string, args ...string) *exec.Cmd {
	argv := []string{"exec", "-u", BoxUID, d.name(t, string(Desk))}
	if end, ok := ctx.Deadline(); ok {
		argv = append(argv, "timeout", "-k", "2", strconv.FormatFloat(max(time.Until(end).Seconds(), 0.001), 'f', 3, 64))
	}
	return exec.CommandContext(ctx, "docker", append(append(argv, "bash", "-c", script, "bash"), args...)...)
}

// shareError is a share script's refusal as domain.ErrRefused with its reason, the deadline of ctx when it passed, or
// the failure of its docker exec.
func shareError(ctx context.Context, err error, stderr string) error {
	var exit *exec.ExitError
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil || errors.As(err, &exit) && exit.ExitCode() == timedOutExit:
		return fmt.Errorf("on the desk: %w", context.DeadlineExceeded)
	case errors.As(err, &exit) && exit.ExitCode() == refusedExit:
		return fmt.Errorf("%w: %s", domain.ErrRefused, strings.TrimSpace(stderr))
	case strings.TrimSpace(stderr) != "":
		return fmt.Errorf("docker exec: %s", lastLines(stderr, 10))
	}
	return fmt.Errorf("docker exec: %w", err)
}
