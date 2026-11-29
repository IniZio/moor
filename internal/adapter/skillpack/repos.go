package skillpack

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
)

// ReposDir is the folder of the home that holds what it says about each repository, in repos/<host>/<owner>/<name>/.
const ReposDir = "repos"

// RepositorySkillsFile is the one extra file at the root of a task's archive when its repository has skills of its
// own. It lists their names, one on each line, so the desk can tell them from the team's. The desk removes it.
const RepositorySkillsFile = ".repository-skills"

// setupFile is the file of a repository's folder that holds its setup command. It and patches/ are not skills.
const (
	setupFile  = "setup"
	patchesDir = "patches/"
)

// repoFolder collects the files of one repository's folder in the home. Each direct child folder that holds a
// SKILL.md is a skill of the repository, and all of them together keep the limits one folder of skills/ has.
type repoFolder struct {
	key       string
	skills    map[string]*repoSkill
	badName   map[string]bool
	rootSkill bool
	setup     string
	patches   []Patch
	patchBad  []string
	problem   []string
	tally
	refused string
}

// repoSkill is one skill folder of a repository. Problem is why it is left out, when it is.
type repoSkill struct {
	files   []entry
	problem string
}

// repoKey names a repository the way the home's folder and a task's repository both can: names compare without case.
func repoKey(host, path string) string { return strings.ToLower(host + "/" + path) }

// Patch is one file directly in a repository's patches/ folder, applied in name order before its setup line.
type Patch struct{ Name, Diff string }

// addRepoFile takes one file under repos/. rest is its path below repos/. A file outside a repository's own
// folder, host/owner/name, is left out, and so is a folder inside patches/.
func (b *Builder) addRepoFile(rest string, f File) {
	parts := strings.SplitN(rest, "/", 4)
	if len(parts) < 4 {
		return
	}
	key, rel := strings.ToLower(strings.Join(parts[:3], "/")), parts[3]
	r := b.repos[key]
	if r == nil {
		r = &repoFolder{key: key, skills: map[string]*repoSkill{}, badName: map[string]bool{}}
		b.repos[key] = r
	}
	if name, ok := strings.CutPrefix(rel, patchesDir); ok {
		if !strings.Contains(name, "/") {
			r.readPatch(name, f)
		}
		return
	}
	name, inner, nested := strings.Cut(rel, "/")
	switch {
	case !nested && rel == setupFile:
		r.readSetup(f)
	case !nested:
		r.rootSkill = r.rootSkill || rel == skillFile
	case !skillName.MatchString(name):
		r.badName[name] = true
	default:
		r.add(name, inner, f)
	}
}

// add takes one file of the skill name. A bad file leaves out its own skill and nothing else. A repository over a
// limit in all leaves out all of its skills, and the repository reads no more.
func (r *repoFolder) add(name, rel string, f File) {
	s := r.skills[name]
	if s == nil {
		s = &repoSkill{}
		r.skills[name] = s
	}
	if r.refused != "" || s.problem != "" {
		return
	}
	if reason := fileProblem(f); reason != "" {
		s.problem = f.Path + " " + reason
		return
	}
	if reason := r.overall(f); reason != "" {
		r.refused = f.Path + " " + reason
		return
	}
	data, err := f.Read()
	switch {
	case err != nil:
		s.problem = fmt.Sprintf("%s could not be read: %v", f.Path, err)
	case bytes.IndexByte(data, 0) >= 0:
		s.problem = f.Path + " is a binary file, and a skill holds text files only"
	default:
		r.count++
		r.total += int64(len(data))
		s.files = append(s.files, entry{rel: rel, data: data, exec: f.Exec})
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

// readPatch takes one patch file. One that is a link, too large or binary leaves out all of the repository's patches,
// since a build with only some of them would not be the one its key names.
func (r *repoFolder) readPatch(name string, f File) {
	if f.Symlink || f.Size > MaxFileBytes {
		r.patchBad = append(r.patchBad, f.Path+" is a link or over "+size(MaxFileBytes))
		return
	}
	data, err := f.Read()
	switch {
	case err != nil:
		r.patchBad = append(r.patchBad, fmt.Sprintf("%s could not be read: %v", f.Path, err))
	case bytes.IndexByte(data, 0) >= 0:
		r.patchBad = append(r.patchBad, f.Path+" is a binary file, and a patch is text")
	default:
		r.patches = append(r.patches, Patch{Name: name, Diff: string(data)})
	}
}

// repoPacks gives the skills and the setup line of each repository, and why any of them are left out. A problem in
// a repository costs no other repository and no team skill anything.
func (b *Builder) repoPacks() (skills map[string]map[string][]entry, setups map[string]string, patches map[string][]Patch, problems []string) {
	skills, setups, patches = map[string]map[string][]entry{}, map[string]string{}, map[string][]Patch{}
	for _, key := range slices.Sorted(maps.Keys(b.repos)) {
		r := b.repos[key]
		placed, skipped := r.place()
		problems = append(problems, skipped...)
		if placed != nil {
			skills[key] = placed
		}
		sort.Strings(r.problem)
		for _, p := range r.problem {
			problems = append(problems, "The setup of "+key+" is not placed: "+p+".")
		}
		if r.setup != "" && len(r.problem) == 0 {
			setups[key] = r.setup
		}
		switch {
		case len(r.patchBad) > 0:
			sort.Strings(r.patchBad)
			problems = append(problems, "The patches of "+key+" are not placed: "+strings.Join(r.patchBad, "; ")+".")
		case len(r.patches) > 0:
			patches[key] = slices.SortedFunc(slices.Values(r.patches), func(a, b Patch) int { return strings.Compare(a.Name, b.Name) })
		}
	}
	return skills, setups, patches, problems
}

// place gives the repository's skills by name, and a sentence for each thing it leaves out. A folder with no skills gives both empty.
func (r *repoFolder) place() (map[string][]entry, []string) {
	var skipped []string
	where := ReposDir + "/" + r.key + "/"
	if r.rootSkill {
		skipped = append(skipped, where+skillFile+" is no longer read, so it is not placed: move it into a folder named for the skill, such as "+where+"<name>/"+skillFile+".")
	}
	if r.refused != "" {
		return nil, append(skipped, fmt.Sprintf("The skills of %s are not placed: %s.", r.key, r.refused))
	}
	for _, name := range slices.Sorted(maps.Keys(r.badName)) {
		skipped = append(skipped, fmt.Sprintf("%s%s is not named in lower case letters, digits and hyphens, so it is not placed.", where, name))
	}
	var placed map[string][]entry
	for _, name := range slices.Sorted(maps.Keys(r.skills)) {
		s := r.skills[name]
		switch {
		case s.problem != "":
			skipped = append(skipped, fmt.Sprintf("The skill %s of %s is not placed: %s.", name, r.key, s.problem))
		case !slices.ContainsFunc(s.files, func(e entry) bool { return e.rel == skillFile }):
			skipped = append(skipped, fmt.Sprintf("%s%s has no %s, so it is not placed.", where, name, skillFile))
		default:
			if placed == nil {
				placed = map[string][]entry{}
			}
			placed[name] = s.files
		}
	}
	return placed, skipped
}

// ArchiveFor is the archive the desk of a task on the repository gets: the team and pinned skills and the
// repository's own, with RepositorySkillsFile naming the own. A repository's skill wins a name clash, being the more specific.
func (p Pack) ArchiveFor(host, path string) ([]byte, error) {
	own, ok := p.repos[repoKey(host, path)]
	if !ok {
		return p.Archive, nil
	}
	files := map[string][]entry{}
	maps.Copy(files, p.files)
	maps.Copy(files, own)
	names := slices.Sorted(maps.Keys(files))
	// The list is a file at the root of the archive, which is the path of a skill with no name.
	files[""] = []entry{{rel: RepositorySkillsFile, data: []byte(strings.Join(slices.Sorted(maps.Keys(own)), "\n") + "\n")}}
	return archive(files, append([]string{""}, names...))
}

// Placement is which skills the desk of a task on a repository gets, and which team skills the repository's own replace.
type Placement struct {
	Team       []string
	Repository []string
	Replaced   []string
}

// PlacedFor names the skills the desk of a task on the repository gets, each sorted. A team or pinned skill that
// the repository has its own of is in Replaced and in Repository, and not in Team.
func (p Pack) PlacedFor(host, path string) Placement {
	own := slices.Sorted(maps.Keys(p.repos[repoKey(host, path)]))
	out := Placement{Repository: own}
	for _, name := range p.Names {
		if _, replaced := slices.BinarySearch(own, name); replaced {
			out.Replaced = append(out.Replaced, name)
		} else {
			out.Team = append(out.Team, name)
		}
	}
	return out
}

// Repositories lists the repositories the home has a folder for that gives a skill, a setup line or patches, as
// host/owner/name in lower case, sorted.
func (p Pack) Repositories() []string {
	seen := map[string]bool{}
	for k := range p.repos {
		seen[k] = true
	}
	for k := range p.setups {
		seen[k] = true
	}
	for k := range p.patches {
		seen[k] = true
	}
	return slices.Sorted(maps.Keys(seen))
}

// SetupFor is the setup command line of the repository, or "" when its folder in the home has none.
func (p Pack) SetupFor(host, path string) string { return p.setups[repoKey(host, path)] }

// PatchesFor is the repository's patch files in the order they apply, none when its folder in the home has none.
func (p Pack) PatchesFor(host, path string) []Patch { return p.patches[repoKey(host, path)] }
