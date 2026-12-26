package docker

import (
	"path"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// treeListing prints what each symbolic link of the commit points at, as git cat-file --batch gives it, a NUL, then the
// commit's tree as a NUL-separated git ls-tree. A link's text holds no NUL, so the first NUL ends the links.
const treeListing = `git ls-tree -r --full-tree HEAD | sed -n 's/^120000 blob \([0-9a-f]*\).*/\1/p' | git cat-file --batch
printf '\0'
git ls-tree -r -z --full-tree HEAD`

// maxLinks is how many links a path is followed through, as Linux bounds a lookup, so a loop ends.
const maxLinks = 40

const (
	modeLink   = "120000"
	kindCommit = "commit"
)

type treeEntry struct{ mode, kind, oid string }

// gitTree is a commit's tree from a treeListing: its entries in order, by path, its folders, and the link texts by object id.
type gitTree struct {
	paths   []string
	entries map[string]treeEntry
	dirs    map[string]bool
	links   map[string]string
}

// setupFiles are the setup inputs and submodules of a treeListing, with their object ids. A link that is an input, or a
// link to a folder of inputs, is recorded by what it points at inside the tree, as setup reads that.
func setupFiles(listing string) []domain.DepFile {
	t := readTree(listing)
	var out []domain.DepFile
	for _, p := range t.paths {
		e := t.entries[p]
		switch {
		case e.kind == kindCommit:
			out = append(out, domain.DepFile{Path: p, Blob: e.oid})
		case e.mode == modeLink && (domain.SetupInput(p) || domain.SetupInputFolder(p)):
			out = append(out, t.linked(p)...)
		case domain.SetupInput(p):
			out = append(out, domain.DepFile{Path: p, Blob: e.oid})
		}
	}
	return out
}

func readTree(listing string) gitTree {
	links, tree, _ := strings.Cut(listing, "\x00")
	t := gitTree{entries: map[string]treeEntry{}, dirs: map[string]bool{".": true}, links: readLinks(links)}
	for _, e := range strings.Split(tree, "\x00") {
		meta, p, ok := strings.Cut(e, "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 3 {
			continue
		}
		t.paths = append(t.paths, p)
		t.entries[p] = treeEntry{f[0], f[1], f[2]}
		for d := path.Dir(p); !t.dirs[d]; d = path.Dir(d) {
			t.dirs[d] = true
		}
	}
	return t
}

// readLinks reads git cat-file --batch output: a header "<oid> <type> <size>", the object, a newline, for each object.
func readLinks(batch string) map[string]string {
	out := map[string]string{}
	for batch != "" {
		header, rest, _ := strings.Cut(batch, "\n")
		f := strings.Fields(header)
		if len(f) != 3 {
			break
		}
		n, err := strconv.Atoi(f[2])
		if err != nil || n > len(rest) {
			break
		}
		out[f[0]] = rest[:n]
		batch = strings.TrimPrefix(rest[n:], "\n")
	}
	return out
}

// linked records the link at p: the file it lands on with its object id, or the folder it lands on with the inputs in it
// under p, or why it lands nowhere in the tree. Each is what a change of the link, its target or its chain changes.
func (t gitTree) linked(p string) []domain.DepFile {
	real, problem := t.resolve(p)
	if problem == "" && t.dirs[real] {
		return append([]domain.DepFile{{Path: p, Blob: "link " + real + "/"}}, t.folder(p, real)...)
	}
	return []domain.DepFile{{Path: p, Blob: t.landing(p, real, problem)}}
}

// landing is what a link at p lands on: a file or submodule and its object id, or why it lands on none.
func (t gitTree) landing(p, real, problem string) string {
	e, ok := t.entries[real]
	switch {
	case problem != "":
		return "link " + t.links[t.entries[p].oid] + ": " + problem
	case t.dirs[real]:
		return "link " + real + "/: a folder"
	case !ok:
		return "link " + t.links[t.entries[p].oid] + ": points at nothing"
	}
	return "link " + real + " " + e.oid
}

// folder records the inputs below the folder real, as the link at p shows them: each at its path below p.
func (t gitTree) folder(p, real string) []domain.DepFile {
	var out []domain.DepFile
	for _, q := range t.paths {
		rel, ok := strings.CutPrefix(q, real+"/")
		if real == "." {
			rel, ok = q, true
		}
		shown := p + "/" + rel
		if !ok || !domain.SetupInput(shown) {
			continue
		}
		blob := t.entries[q].oid
		if t.entries[q].mode == modeLink {
			r, problem := t.resolve(q)
			blob = t.landing(q, r, problem)
		}
		out = append(out, domain.DepFile{Path: shown, Blob: blob})
	}
	return out
}

// resolve follows p through the tree's links, maxLinks at most, and gives the path it lands on, or why it lands outside
// the tree. The path may name nothing.
func (t gitTree) resolve(p string) (string, string) {
	parts, hops := strings.Split(p, "/"), 0
	cur := "."
	for i := 0; i < len(parts); i++ {
		next := path.Join(cur, parts[i])
		e := t.entries[next]
		if e.mode != modeLink {
			cur = next
			continue
		}
		if hops++; hops > maxLinks {
			return "", "more than " + strconv.Itoa(maxLinks) + " links"
		}
		target, ok := t.links[e.oid]
		if !ok {
			return "", "its target could not be read"
		}
		to := path.Join(path.Dir(next), target)
		if path.IsAbs(target) || to == ".." || strings.HasPrefix(to, "../") {
			return "", "leaves the repository"
		}
		parts, cur, i = append(strings.Split(to, "/"), parts[i+1:]...), ".", -1
	}
	return cur, ""
}
