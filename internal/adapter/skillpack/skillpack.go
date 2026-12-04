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
	files   map[string][]entry
	// repos are the skills of each repository's own, by repoKey. They reach only a task on that repository, which
	// ArchiveFor gives.
	repos   map[string]map[string][]entry
	patches map[string][]Patch
	// notes are the team notes of each repository, by repoKey.
	notes map[string][]byte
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
	tally
	repos map[string]*repoFolder
}

// tally counts what a Builder, or one repository's folder, has read, for the limits on all of it.
type tally struct {
	count int
	total int64
}

func NewBuilder() *Builder {
	return &Builder{files: map[string][]entry{}, badName: map[string]bool{}, repos: map[string]*repoFolder{}}
}

// Add takes one file of the home. A file outside skills/ and repos/, and a file directly in skills/, such as a lock
// file, is not a skill's and is left out.
func (b *Builder) Add(f File) {
	if rest, ok := strings.CutPrefix(f.Path, ReposDir+"/"); ok {
		b.addRepoFile(rest, f)
		return
	}
	rest, ok := strings.CutPrefix(f.Path, Dir+"/")
	name, rel, nested := strings.Cut(rest, "/")
	if !ok || !nested {
		return
	}
	switch {
	case !skillName.MatchString(name):
		b.badName[name] = true
	default:
		b.AddAs(name, rel, f)
	}
}

// AddAs takes one file of the skill name, at rel inside its folder. A pinned skill comes this way, from a folder of
// another repository whose path is f.Path.
func (b *Builder) AddAs(name, rel string, f File) {
	if b.refused != "" {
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
	if reason := fileProblem(f); reason != "" {
		return reason
	}
	return b.overall(f)
}

// fileProblem says how f breaks a limit on one file, or gives "".
func fileProblem(f File) string {
	switch {
	case f.Symlink:
		return "is a link, and a skill holds plain files only"
	case f.Size > MaxFileBytes:
		return fmt.Sprintf("is %s, over the cap of %s for one file", size(f.Size), size(MaxFileBytes))
	}
	return ""
}

// overall says how f would break a limit on all the files, or gives "".
func (t tally) overall(f File) string {
	switch {
	case t.count+1 > MaxFiles:
		return fmt.Sprintf("is file %d, over the cap of %d files", t.count+1, MaxFiles)
	case t.total+f.Size > MaxTotalBytes:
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
	p := b.skills()
	repos, patches, notes, problems := b.repoPacks()
	p.repos, p.patches, p.notes = repos, patches, notes
	p.Problem = strings.Join(slices.DeleteFunc(append([]string{p.Problem}, problems...), func(s string) bool { return s == "" }), " ")
	return p
}

func (b *Builder) skills() Pack {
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
	kept := map[string][]entry{}
	for _, name := range names {
		kept[name] = b.files[name]
	}
	return packOf(kept, problem)
}

// With adds the skills of the pinned packs to p's. A name p has already stays p's, the home's own folder, and the
// clash is named in the problem.
func (p Pack) With(pinned ...Pack) Pack {
	files := map[string][]entry{}
	for name, f := range p.files {
		files[name] = f
	}
	problems := []string{}
	if p.Problem != "" {
		problems = append(problems, p.Problem)
	}
	for _, q := range pinned {
		if q.Problem != "" {
			problems = append(problems, q.Problem)
		}
		for _, name := range q.Names {
			if reason := p.clash(name); reason != "" {
				problems = append(problems, fmt.Sprintf("The pinned skill %s is not placed: %s.", name, reason))
				continue
			}
			files[name] = q.files[name]
		}
	}
	out := packOf(files, strings.Join(problems, " "))
	out.repos, out.patches, out.notes = p.repos, p.patches, p.notes
	return out
}

// clash says why a pinned skill of that name cannot be placed beside p's, or gives "".
func (p Pack) clash(name string) string {
	if _, taken := p.files[name]; taken {
		return fmt.Sprintf("%s/%s in the home has its name", Dir, name)
	}
	return ""
}

func packOf(files map[string][]entry, problem string) Pack {
	if len(files) == 0 {
		return Pack{Problem: problem}
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	archive, err := archive(files, names)
	if err != nil {
		return Pack{Problem: "The skills are not placed: they could not be archived: " + err.Error() + "."}
	}
	return Pack{Names: names, Archive: archive, Problem: problem, files: files}
}

// archive writes the named skills in a fixed order with no times or owners, so the same skills make the same bytes.
func archive(skills map[string][]entry, names []string) ([]byte, error) {
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	tw := tar.NewWriter(gz)
	for _, name := range names {
		files := slices.Clone(skills[name])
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
