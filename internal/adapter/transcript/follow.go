package transcript

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Script prints, for each transcript file below $HOME/$1 whose name ends in $2 and that holds more than the offsets
// after it name, a header line "@@moor <start> <length> <path>" and then the file's bytes from start. Each offset is
// an argument "<path>=<bytes>". A file that grew since is read from the offset on, one that shrank from its start.
const Script = `d="$HOME/$1"; s="$2"; shift 2; [ -d "$d" ] || exit 0
find "$d" -type f -name "*$s" | while IFS= read -r f; do
  o=0; for a; do case "$a" in "$f="*) o=${a#"$f="};; esac; done
  n=$(wc -c <"$f"); [ "$o" -le "$n" ] || o=0
  [ "$n" -gt "$o" ] || continue
  printf '@@moor %s %s %s\n' "$o" "$((n-o))" "$f"
  tail -c +"$((o+1))" "$f" | head -c "$((n-o))"
done`

// Follower reads the new lines of one task's transcript files, each call from where the last one stopped. It is not
// safe for concurrent use.
type Follower struct {
	rd     Reader
	parser Parser
	seen   map[string]int64
}

// Follow is the follower of the harness's transcript, false for a harness whose transcript no parser reads.
func Follow(harness string) (*Follower, bool) {
	rd, ok := For(harness)
	if !ok || rd.Parser == nil {
		return nil, false
	}
	return &Follower{rd: rd, parser: rd.Parser(), seen: map[string]int64{}}, true
}

// Args are the arguments of the shell that runs Script for the next read: -c, the script, its name, then its own.
func (f *Follower) Args() []string {
	args := []string{"-c", Script, "sh", f.rd.Dir, f.rd.Suffix}
	for _, p := range slices.Sorted(maps.Keys(f.seen)) {
		args = append(args, p+"="+strconv.FormatInt(f.seen[p], 10))
	}
	return args
}

// Read parses the output of Script. It takes a file only up to its last whole line, so a line half written is read
// whole next time.
func (f *Follower) Read(r io.Reader) ([]Item, error) {
	br := bufio.NewReader(r)
	var out []Item
	for {
		head, err := br.ReadString('\n')
		if errors.Is(err, io.EOF) && head == "" {
			return out, nil
		}
		if err != nil {
			return out, fmt.Errorf("read the transcript header: %w", err)
		}
		items, err := f.file(br, head)
		out = append(out, items...)
		if err != nil {
			return out, err
		}
	}
}

// file reads the bytes the header announces, and parses the whole lines of them.
func (f *Follower) file(br *bufio.Reader, head string) ([]Item, error) {
	parts := strings.SplitN(strings.TrimSuffix(head, "\n"), " ", 4)
	if len(parts) != 4 || parts[0] != "@@moor" {
		return nil, fmt.Errorf("read the transcript: unexpected line %q", head)
	}
	start, err1 := strconv.ParseInt(parts[1], 10, 64)
	n, err2 := strconv.ParseInt(parts[2], 10, 64)
	if err1 != nil || err2 != nil || n < 0 {
		return nil, fmt.Errorf("read the transcript: bad header %q", head)
	}
	chunk := make([]byte, n)
	got, err := io.ReadFull(br, chunk)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("read the transcript: %w", err)
	}
	chunk = chunk[:got]
	if end := bytes.LastIndexByte(chunk, '\n'); end >= 0 {
		chunk = chunk[:end+1]
	} else {
		chunk = nil
	}
	f.seen[parts[3]] = start + int64(len(chunk))
	var out []Item
	for _, l := range splitLines(chunk) {
		out = append(out, f.parser.Line(l)...)
	}
	return out, nil
}

func splitLines(b []byte) [][]byte {
	var out [][]byte
	for l := range bytes.SplitSeq(b, []byte("\n")) {
		if len(bytes.TrimSpace(l)) > 0 {
			out = append(out, l)
		}
	}
	return out
}
