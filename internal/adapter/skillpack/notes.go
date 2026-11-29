package skillpack

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
)

// ReposDir is the folder of the home that holds what it says about each repository, in repos/<host>/<owner>/<name>/.
const ReposDir = "repos"

// NotesName is the skill folder a repository's notes are placed as, for a task on that repository only. Team skills
// may not take the name, so a desk that finds it knows the repository has notes.
const NotesName = "repository-notes"

// setupFile is the file of a repository's folder that holds its setup command. It and patches/ are not notes.
const (
	setupFile  = "setup"
	patchesDir = "patches/"
)

// repoFolder collects the files of one repository's folder in the home.
type repoFolder struct {
	notes   *Builder
	setup   string
	problem []string
}

// repoKey names a repository the way the home's folder and a task's repository both can: names compare without case.
func repoKey(host, path string) string { return strings.ToLower(host + "/" + path) }

// addRepoFile takes one file under repos/. rest is its path below repos/. A file outside a repository's own
// folder, host/owner/name, is left out, and so is patches/, which is not read yet.
func (b *Builder) addRepoFile(rest string, f File) {
	parts := strings.SplitN(rest, "/", 4)
	if len(parts) < 4 {
		return
	}
	key, rel := strings.ToLower(strings.Join(parts[:3], "/")), parts[3]
	r := b.repos[key]
	if r == nil {
		r = &repoFolder{notes: NewBuilder()}
		b.repos[key] = r
	}
	switch {
	case strings.HasPrefix(rel, patchesDir):
	case rel == setupFile:
		r.readSetup(f)
	default:
		r.notes.AddAs(NotesName, rel, f)
	}
}

// readSetup takes the setup file: one command line, which a trailing newline does not make two.
func (r *repoFolder) readSetup(f File) {
	if f.Symlink || f.Size > MaxFileBytes {
		r.problem = append(r.problem, f.Path+" is a link or too large, and a setup file is one command line")
		return
	}
	data, err := f.Read()
	if err != nil {
		r.problem = append(r.problem, fmt.Sprintf("%s could not be read: %v", f.Path, err))
		return
	}
	line := strings.TrimSpace(string(data))
	if strings.ContainsAny(line, "\n\x00") {
		r.problem = append(r.problem, f.Path+" holds more than one line, and a setup file is one command line")
		return
	}
	r.setup = line
}

// repoPacks gives the notes and the setup line of each repository, and why any repository's are left out. A
// repository with a problem gets none of its own and costs no other repository anything.
func (b *Builder) repoPacks() (notes map[string][]entry, setups map[string]string, problems []string) {
	notes, setups = map[string][]entry{}, map[string]string{}
	for _, key := range slices.Sorted(maps.Keys(b.repos)) {
		r := b.repos[key]
		files, problem := r.placeNotes(key)
		if problem != "" {
			problems = append(problems, problem)
		}
		if files != nil {
			notes[key] = files
		}
		sort.Strings(r.problem)
		for _, p := range r.problem {
			problems = append(problems, "The setup of "+key+" is not placed: "+p+".")
		}
		if r.setup != "" && len(r.problem) == 0 {
			setups[key] = r.setup
		}
	}
	return notes, setups, problems
}

// placeNotes gives the files of the repository's notes, or why they are not placed. A folder with no notes gives both empty.
func (r *repoFolder) placeNotes(key string) ([]entry, string) {
	files := r.notes.files[NotesName]
	switch {
	case r.notes.refused != "":
		return nil, fmt.Sprintf("The notes of %s are not placed: %s.", key, r.notes.refused)
	case len(files) == 0:
		return nil, ""
	case !slices.ContainsFunc(files, func(e entry) bool { return e.rel == skillFile }):
		return nil, fmt.Sprintf("The notes of %s are not placed: %s/%s has no %s.", key, ReposDir, key, skillFile)
	}
	return files, ""
}

// ArchiveFor is the archive the desk of a task on the repository gets: the team skills and, when the home holds
// notes for the repository, one more folder, NotesName. Notes win a name clash, which only a reserved name could cause.
func (p Pack) ArchiveFor(host, path string) ([]byte, error) {
	notes, ok := p.notes[repoKey(host, path)]
	if !ok {
		return p.Archive, nil
	}
	files := map[string][]entry{}
	maps.Copy(files, p.files)
	files[NotesName] = notes
	return archive(files, slices.Sorted(maps.Keys(files)))
}

// PlacedFor names the folders the desk of a task on the repository gets, in the order of its archive.
func (p Pack) PlacedFor(host, path string) []string {
	names := slices.Clone(p.Names)
	if _, ok := p.notes[repoKey(host, path)]; ok {
		names = append(names, NotesName)
		slices.Sort(names)
	}
	return names
}

// SetupFor is the setup command line of the repository, or "" when its folder in the home has none.
func (p Pack) SetupFor(host, path string) string { return p.setups[repoKey(host, path)] }
