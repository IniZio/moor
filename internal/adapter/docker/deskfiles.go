package docker

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// deskHome turns a folder that starts with ~ into one below the desk user's home.
const deskHome = `d=$1; case $d in "~" | "~/"*) d=$HOME${d#"~"} ;; esac`

// deskList prints size, sha256 and path of each regular file below $1 matching $2 with no link anywhere in its path.
// Before it hashes a file it refuses more than $3 such files, or more than $4 bytes of them.
const deskList = deskHome + `
cd -- "$d" 2>/dev/null || exit 0
root=$(pwd -P); recs=(); sizes=(); total=0
shopt -s nullglob
for f in $2; do
  [ "$(realpath -e -- "$f" 2>/dev/null)" = "$root/$f" ] && [ -f "$f" ] && recs+=("$f")
done
[ ${#recs[@]} -le "$3" ] || { echo "$1 holds more than $3 files that match $2" >&2; exit 3; }
for f in "${recs[@]}"; do s=$(stat -c %s -- "$f"); sizes+=("$s"); total=$((total + s)); done
[ "$total" -le "$4" ] || { echo "the files below $1 that match $2 are $total bytes, over the $4 moor saves" >&2; exit 3; }
for i in "${!recs[@]}"; do printf '%s %s %s\0' "${sizes[i]}" "$(sha256sum < "${recs[i]}" | cut -c1-64)" "${recs[i]}"; done`

const deskRead = deskHome + `
cd -- "$d" 2>/dev/null && root=$(pwd -P) && p=$(realpath -e -- "$2" 2>/dev/null) && [ -f "$p" ] &&
  case $p in "$root"/?*) exec cat -- "$p" ;; esac
echo "$2 is no file below $1" >&2; exit 3`

// DeskFiles lists the regular files below dir on the task's desk whose paths from dir match the glob pattern.
func (d *Docker) DeskFiles(ctx context.Context, t domain.TaskID, dir, pattern string) ([]SharedFile, error) {
	if err := checkTask(t); err != nil {
		return nil, err
	}
	var out, errOut bytes.Buffer
	cmd := d.onDesk(ctx, t, deskList, dir, pattern, strconv.Itoa(domain.MaxSessionFiles), strconv.Itoa(domain.MaxSessionBytes))
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := shareError(ctx, cmd.Run(), errOut.String()); err != nil {
		return nil, fmt.Errorf("list %s on the desk: %w", dir, err)
	}
	if out.Len() == 0 {
		return []SharedFile{}, nil
	}
	return sharedFiles(strings.Split(strings.TrimSuffix(out.String(), "\x00"), "\x00"))
}

// OpenDesk streams the regular file at path below dir on the task's desk. Close says how the read ended.
func (d *Docker) OpenDesk(ctx context.Context, t domain.TaskID, dir, path string) (io.ReadCloser, error) {
	if err := checkTask(t); err != nil {
		return nil, err
	}
	return d.openOnDesk(ctx, t, path, deskRead, dir, path)
}
