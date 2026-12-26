package domain

import (
	"fmt"
	"io/fs"
	"time"
)

// SessionFile is one file of an agent's saved session, by its path below the folder the agent declares.
type SessionFile struct {
	Path string  `json:"path"`
	Size int64   `json:"size"`
	Sum  BlobSum `json:"sha256"`
}

// SavedSession is a task's one record of its agent's session, overwritten by each save; the bytes are under SessionBlobKey.
type SavedSession struct {
	Task    TaskID
	Harness string
	Run     int64
	Files   []SessionFile
	SavedAt time.Time
}

// MaxSessionBytes and MaxSessionFiles cap a saved session: 32 MiB goes up within a save's one-minute wait at 1 MB/s.
const (
	MaxSessionBytes = 32 << 20
	MaxSessionFiles = 64
)

// SessionBlobKey is where the file at path of a task's saved session lives; a later save of it overwrites it.
func SessionBlobKey(task TaskID, path string) string {
	return "sessions/" + string(task) + "/" + path
}

// CheckSession says, in words for the task's rows, why files are not a session moor saves.
func CheckSession(files []SessionFile) error {
	var size int64
	for _, f := range files {
		if !fs.ValidPath(f.Path) || f.Path == "." || f.Size < 0 {
			return fmt.Errorf("%w: the agent's session names %q, which is no file below its folder", ErrRefused, f.Path)
		}
		size += f.Size
	}
	switch {
	case len(files) > MaxSessionFiles:
		return fmt.Errorf("%w: the agent's session is %d files, over the %d moor saves; a message later gives the agent a written summary instead",
			ErrRefused, len(files), MaxSessionFiles)
	case size > MaxSessionBytes:
		return fmt.Errorf("%w: the agent's session is %.1f MiB, over the %d MiB moor saves; a message later gives the agent a written summary instead",
			ErrRefused, float64(size)/(1<<20), MaxSessionBytes>>20)
	}
	return nil
}
