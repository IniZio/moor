// Package transcript reads what a harness's session spent from the transcript files it writes in the desk. Each
// harness has its own reader; a harness with none reports nothing.
package transcript

import (
	"io"

	"github.com/IniZio/moor/internal/domain"
)

// Reader reads one harness's transcripts: the files below Dir, a path under the desk user's home, whose names end
// in Suffix, read one after another in no set order.
type Reader struct {
	Dir    string
	Suffix string
	Read   func(io.Reader) (domain.Usage, error)
}

var readers = map[string]Reader{
	"claude": {Dir: ".claude/projects", Suffix: ".jsonl", Read: claudeUsage},
}

// For is the reader of the harness, false for one whose transcript none reads.
func For(harness string) (Reader, bool) {
	r, ok := readers[harness]
	return r, ok
}
