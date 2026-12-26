package docker

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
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

// deskWrite writes stdin to the file $2 below $1, the folders between made, refusing a path with . or .. in it, one that
// passes a link, and a file that is not a regular one. It writes beside the file and moves it in place.
const deskWrite = deskHome + `
p=$2
case /$p/ in */./* | */../* | //*) echo "$p is no file below $1" >&2; exit 3 ;; esac
mkdir -p -- "$d" && cd -- "$d" && root=$(pwd -P) || exit 3
dir=$(dirname -- "$p")
want=$root; [ "$dir" = . ] || want=$root/$dir
[ "$(realpath -m -- "$dir")" = "$want" ] || { echo "$p passes a link below $1" >&2; exit 3; }
mkdir -p -- "$dir" &&
  [ "$(realpath -e -- "$dir")" = "$want" ] || { echo "$p passes a link below $1" >&2; exit 3; }
{ [ -L "$p" ] || { [ -e "$p" ] && [ ! -f "$p" ]; }; } && { echo "$p is no regular file below $1" >&2; exit 3; }
tmp=$(mktemp -- "$dir/.moor-put.XXXXXX") && cat > "$tmp" && mv -f -- "$tmp" "$p" || { rm -f -- "$tmp"; exit 1; }`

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

// PutDesk writes body to the file at path below dir on the task's desk.
func (d *Docker) PutDesk(ctx context.Context, t domain.TaskID, dir, path string, body []byte) error {
	if err := checkTask(t); err != nil {
		return err
	}
	var errOut bytes.Buffer
	cmd := d.onDesk(ctx, t, deskWrite, dir, path)
	cmd.Args = slices.Insert(cmd.Args, 2, "-i")
	cmd.Stdin, cmd.Stderr = bytes.NewReader(body), &errOut
	if err := shareError(ctx, cmd.Run(), errOut.String()); err != nil {
		return fmt.Errorf("write %s below %s on the desk: %w", path, dir, err)
	}
	return nil
}

// OpenDesk streams the regular file at path below dir on the task's desk. Close says how the read ended.
func (d *Docker) OpenDesk(ctx context.Context, t domain.TaskID, dir, path string) (io.ReadCloser, error) {
	if err := checkTask(t); err != nil {
		return nil, err
	}
	return d.openOnDesk(ctx, t, path, deskRead, dir, path)
}
