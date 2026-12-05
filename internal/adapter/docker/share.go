package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"

	"github.com/IniZio/moor/internal/domain"
)

const refusedExit = 3

// shareList prints the folder the files' paths start from, then each regular file as its size, sha256 and path,
// each record ended by a NUL. A symbolic link is not followed below the path, and the path must resolve below /share.
const shareList = `p=$(realpath -e -- "$1" 2>/dev/null) || { echo "there is nothing at $1 on the desk" >&2; exit 3; }
case $p in /share/?*) ;; *) echo "$1 is not below /share, the folder the desk shares with its Boxes" >&2; exit 3 ;; esac
one() { printf '%s %s %s\0' "$(stat -c %s -- "$1")" "$(sha256sum < "$1" | cut -c1-64)" "$1"; }
if [ -d "$p" ]; then
  cd "$p" && printf '%s\0' "$p" && find . -type f -printf '%P\0' | while IFS= read -r -d '' f; do one "$f"; done
elif [ -f "$p" ]; then
  cd "${p%/*}" && printf '%s\0' "${p%/*}" && one "${p##*/}"
else
  echo "$1 is no regular file or folder" >&2; exit 3
fi`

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
	cmd := exec.CommandContext(ctx, "docker", "exec", "-u", BoxUID, d.name(t, string(Desk)), "bash", "-c", shareList, "sh", path)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := shareError(cmd.Run(), errOut.String()); err != nil {
		return "", nil, fmt.Errorf("list %s on the desk: %w", path, err)
	}
	records := strings.Split(strings.TrimSuffix(out.String(), "\x00"), "\x00")
	files := []SharedFile{}
	for _, rec := range records[1:] {
		size, rest, _ := strings.Cut(rec, " ")
		sum, rel, _ := strings.Cut(rest, " ")
		n, err := strconv.ParseInt(size, 10, 64)
		if err != nil || len(sum) != 64 || rel == "" {
			return "", nil, fmt.Errorf("list %s on the desk: unreadable %q", path, rec)
		}
		files = append(files, SharedFile{Path: rel, Size: n, SHA256: sum})
	}
	return records[0], files, nil
}

// OpenShare streams the file at path below /share on the task's desk. Close says how the read ended.
func (d *Docker) OpenShare(ctx context.Context, t domain.TaskID, path string) (io.ReadCloser, error) {
	if err := checkTask(t); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "docker", "exec", "-u", BoxUID, d.name(t, string(Desk)), "sh", "-c", shareRead, "sh", path)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("read %s on the desk: %w", path, err)
	}
	r := &shareReader{ReadCloser: out, cmd: cmd, path: path}
	cmd.Stderr = &r.errOut
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("read %s on the desk: %w", path, err)
	}
	return r, nil
}

type shareReader struct {
	io.ReadCloser
	cmd    *exec.Cmd
	path   string
	errOut bytes.Buffer
	once   sync.Once
	err    error
}

func (r *shareReader) Close() error {
	r.once.Do(func() {
		_, _ = io.Copy(io.Discard, r.ReadCloser)
		if err := shareError(r.cmd.Wait(), r.errOut.String()); err != nil {
			r.err = fmt.Errorf("read %s on the desk: %w", r.path, err)
		}
	})
	return r.err
}

// shareError is a share script's refusal as domain.ErrRefused with its reason, or the failure of its docker exec.
func shareError(err error, stderr string) error {
	var exit *exec.ExitError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &exit) && exit.ExitCode() == refusedExit:
		return fmt.Errorf("%w: %s", domain.ErrRefused, strings.TrimSpace(stderr))
	case strings.TrimSpace(stderr) != "":
		return fmt.Errorf("docker exec: %s", lastLines(stderr, 10))
	}
	return fmt.Errorf("docker exec: %w", err)
}
