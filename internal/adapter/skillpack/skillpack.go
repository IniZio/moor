package skillpack

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Dir is the folder of the home that holds the skills, one folder for each skill.
const Dir = "skills"

// The limits. They bound what the portal keeps for each home commit and what a desk downloads. A file with a
// NUL byte is binary and is refused, so a skill is text and small files only: its SKILL.md, scripts and notes.
const (
	MaxFiles      = 500
	MaxFileBytes  = 512 << 10
	MaxTotalBytes = 4 << 20
)

// skillName is what a skill's folder may be called: lower case letters, digits and hyphens, as a harness reads it.
var skillName = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,63}$")

// skillFile is the file that makes a folder a skill.
const skillFile = "SKILL.md"

// Pack is the skills of one home commit.
type Pack struct {
	// Names lists the skills in the archive, sorted.
	Names []string
	// Archive is a gzip tar of the skills, with each file under its skill's folder. Nil with no skills.
	Archive []byte
	// Problem says in plain words why a skill is not in the archive, or why none is. It is empty when every folder
	// under skills/ is in it.
	Problem string
}

// File is one file of the home, offered to a Builder before its content is read.
type File struct {
	// Path is the file's path from the root of the home, such as skills/audit/SKILL.md.
	Path    string
	Size    int64
	Exec    bool
	Symlink bool
	Read    func() ([]byte, error)
}

type entry struct {
	rel  string
	data []byte
	exec bool
}

// Builder collects the files of skills/ and makes the Pack. The first file over a limit refuses all of skills/,
// and the Builder reads nothing after it.
type Builder struct {
	files   map[string][]entry
	badName map[string]bool
	refused string
	count   int
	total   int64
}

func NewBuilder() *Builder {
	return &Builder{files: map[string][]entry{}, badName: map[string]bool{}}
}

// Add takes one file of the home. A file outside skills/ and a file directly in skills/, such as a lock file, is
// not a skill's and is left out.
func (b *Builder) Add(f File) {
	rest, ok := strings.CutPrefix(f.Path, Dir+"/")
	name, rel, nested := strings.Cut(rest, "/")
	if !ok || !nested || b.refused != "" {
		return
	}
	if !skillName.MatchString(name) {
		b.badName[name] = true
		return
	}
	if reason := b.over(f); reason != "" {
		b.refused = f.Path + " " + reason
		return
	}
	data, err := f.Read()
	if err != nil {
		b.refused = fmt.Sprintf("%s could not be read: %v", f.Path, err)
		return
	}
	if bytes.IndexByte(data, 0) >= 0 {
		b.refused = f.Path + " is a binary file, and a skill holds text files only"
		return
	}
	b.count++
	b.total += int64(len(data))
	b.files[name] = append(b.files[name], entry{rel: rel, data: data, exec: f.Exec})
}

// over says how f would break a limit, or gives "".
func (b *Builder) over(f File) string {
	switch {
	case f.Symlink:
		return "is a link, and a skill holds plain files only"
	case f.Size > MaxFileBytes:
		return fmt.Sprintf("is %s, over the cap of %s for one file", size(f.Size), size(MaxFileBytes))
	case b.count+1 > MaxFiles:
		return fmt.Sprintf("is file %d, over the cap of %d files", b.count+1, MaxFiles)
	case b.total+f.Size > MaxTotalBytes:
		return fmt.Sprintf("takes the skills over the cap of %s in all", size(MaxTotalBytes))
	}
	return ""
}

func size(n int64) string {
	if n >= 1<<20 && n%(1<<20) == 0 {
		return fmt.Sprintf("%d MiB", n>>20)
	}
	return fmt.Sprintf("%d KiB", (n+1023)>>10)
}

// Pack makes the archive of the folders that are skills. A folder with no SKILL.md, or with a name a harness
// would not read, is left out and named in the problem.
func (b *Builder) Pack() Pack {
	if b.refused != "" {
		return Pack{Problem: "The skills are not placed: " + b.refused + "."}
	}
	var skipped []string
	for name := range b.badName {
		skipped = append(skipped, fmt.Sprintf("skills/%s is not named in lower case letters, digits and hyphens", name))
	}
	var names []string
	for name, files := range b.files {
		if slices.ContainsFunc(files, func(e entry) bool { return e.rel == skillFile }) {
			names = append(names, name)
		} else {
			skipped = append(skipped, fmt.Sprintf("skills/%s has no %s", name, skillFile))
		}
	}
	sort.Strings(names)
	sort.Strings(skipped)
	problem := ""
	if len(skipped) > 0 {
		problem = "These are not placed: " + strings.Join(skipped, "; ") + "."
	}
	if len(names) == 0 {
		return Pack{Problem: problem}
	}
	archive, err := b.archive(names)
	if err != nil {
		return Pack{Problem: "The skills are not placed: they could not be archived: " + err.Error() + "."}
	}
	return Pack{Names: names, Archive: archive, Problem: problem}
}

// archive writes the named skills in a fixed order with no times or owners, so the same skills make the same bytes.
func (b *Builder) archive(names []string) ([]byte, error) {
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	tw := tar.NewWriter(gz)
	for _, name := range names {
		files := b.files[name]
		slices.SortFunc(files, func(x, y entry) int { return strings.Compare(x.rel, y.rel) })
		for _, e := range files {
			if err := writeEntry(tw, path.Join(name, e.rel), e); err != nil {
				return nil, err
			}
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		return nil, fmt.Errorf("close the archive: %w", err)
	}
	return out.Bytes(), nil
}

func writeEntry(tw *tar.Writer, name string, e entry) error {
	mode := int64(0o644)
	if e.exec {
		mode = 0o755
	}
	hdr := &tar.Header{Name: name, Mode: mode, Size: int64(len(e.data)), Typeflag: tar.TypeReg, Format: tar.FormatPAX}
	if err := tw.WriteHeader(hdr); err != nil {
		return fmt.Errorf("header of %s: %w", name, err)
	}
	if _, err := tw.Write(e.data); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}
