package domain

import (
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"slices"
	"strings"
	"time"
	"unicode"
)

// ResultVersion is one publish of a task: a version of its output Output, and the Nth publish of the task. Digest is
// unique within a task. WithdrawnBy is the later
// version that took this one back, zero while it stands; a withdrawn version keeps its row and loses its page.
type ResultVersion struct {
	Task           TaskID
	N              int
	Output         string
	EntryURL       string
	Line           string
	Summary        string
	Digest         string
	PublishedAt    time.Time
	WithdrawnAt    time.Time
	WithdrawnBy    int
	WithdrawReason string
	// Manifest lists the files of a version published to the blob store, nil for a page kept inline. A withdrawn
	// version keeps it, so the blobs it names can be deleted again until they are gone.
	Manifest *ResultManifest
}

// ResultFile is one file of a published result, held in the blob store under ResultBlobKey.
type ResultFile struct {
	Path        string  `json:"path"`
	Size        int64   `json:"size"`
	Sum         BlobSum `json:"sha256"`
	ContentType string  `json:"type"`
}

// ResultManifest is a result published as files. Entry is the path of its page; the others are what the page links.
type ResultManifest struct {
	Entry string       `json:"entry"`
	Files []ResultFile `json:"files"`
}

// ResultPage is what a version serves: its page kept inline, or the manifest of its files. Report is the version's
// summary when that summary is its page's own markdown, such as the table moor drew from a table's data, else empty.
type ResultPage struct {
	Inline   []byte
	Manifest *ResultManifest
	Report   string
}

// ResultBlobKey is where a task's file with sum lives. The key is per task, so withdrawing a version deletes blobs
// no other task can name.
func ResultBlobKey(task TaskID, sum BlobSum) string {
	return "results/" + string(task) + "/" + sum.String()
}

// File is the file at path.
func (m ResultManifest) File(path string) (ResultFile, bool) {
	for _, f := range m.Files {
		if f.Path == path {
			return f, true
		}
	}
	return ResultFile{}, false
}

// MaxResultFiles caps a manifest's files, and MaxResultPathBytes and MaxResultTypeBytes what each says, so a manifest
// at its caps stays under half the 1 MiB a link frame carries.
const (
	MaxResultFiles     = 256
	MaxResultPathBytes = 256
	MaxResultTypeBytes = 128
)

// MaxResultFileBytes is the largest file a publish takes: 5 GiB, the most one S3 PUT stores.
const MaxResultFileBytes = 5 << 30

// ErrBadManifest is a manifest that names no page, a path twice, or a path a URL cannot carry as it is.
var ErrBadManifest = errors.New("bad result manifest")

// Check says how m is not a manifest the portal can serve.
func (m ResultManifest) Check() error {
	if len(m.Files) > MaxResultFiles {
		return fmt.Errorf("%w: %d files, over the cap of %d", ErrBadManifest, len(m.Files), MaxResultFiles)
	}
	seen := make(map[string]bool, len(m.Files))
	for _, f := range m.Files {
		_, _, err := mime.ParseMediaType(f.ContentType)
		switch {
		case !fs.ValidPath(f.Path) || f.Path == "." || strings.ContainsFunc(f.Path, badPathRune):
			return fmt.Errorf("%w: %q is no relative path of plain segments", ErrBadManifest, f.Path)
		case len(f.Path) > MaxResultPathBytes:
			return fmt.Errorf("%w: a path of %d bytes, over the cap of %d", ErrBadManifest, len(f.Path), MaxResultPathBytes)
		case len(f.ContentType) > MaxResultTypeBytes:
			return fmt.Errorf("%w: the type of %s is %d bytes, over the cap of %d", ErrBadManifest, f.Path, len(f.ContentType), MaxResultTypeBytes)
		case seen[f.Path]:
			return fmt.Errorf("%w: %s is listed twice", ErrBadManifest, f.Path)
		case f.Size < 0 || err != nil:
			return fmt.Errorf("%w: %s needs a size and a content type", ErrBadManifest, f.Path)
		}
		seen[f.Path] = true
	}
	if !seen[m.Entry] {
		return fmt.Errorf("%w: the entry %q is not one of its files", ErrBadManifest, m.Entry)
	}
	return nil
}

func badPathRune(r rune) bool { return r == '\\' || r == '?' || r == '#' || unicode.IsControl(r) }

// ResultBlobs lists the blob keys of the versions in gone, less those a version in standing still names.
func ResultBlobs(id TaskID, gone, standing []ResultVersion) []string {
	keys := func(vs []ResultVersion) []string {
		var out []string
		for _, v := range vs {
			if v.Manifest != nil {
				for _, f := range v.Manifest.Files {
					out = append(out, ResultBlobKey(id, f.Sum))
				}
			}
		}
		return out
	}
	kept := keys(standing)
	drop := keys(gone)
	slices.Sort(drop)
	return slices.DeleteFunc(slices.Compact(drop), func(k string) bool { return slices.Contains(kept, k) })
}

// Withdrawal is an earlier version a publish takes back, and the one line that says why.
type Withdrawal struct {
	Version int    `json:"version"`
	Reason  string `json:"reason"`
}

// WithdrawnError is a read of the page of a version a later one withdrew.
type WithdrawnError struct {
	Version, By int
	Reason      string
}

func (e *WithdrawnError) Error() string {
	return fmt.Sprintf("version %d was withdrawn by version %d: %s", e.Version, e.By, e.Reason)
}
