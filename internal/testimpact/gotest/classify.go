package gotest

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/IniZio/moor/internal/testimpact"
)

// Classify reads the difference between revision from and revision to (the working tree when to is empty) of the files a map covers, and says what changed in the terms Select takes.
//
// The fallbacks, each a case where the map cannot see what a change does, set Change.All:
// go.mod or go.sum; a Go file with a new build constraint, compiler directive, blank or dot import or an import of a package the map does not cover;
// a file the map has no entry for; a file that does not parse; an added or removed method or init function; a changed TestMain;
// a changed struct type; a package-level variable whose initializer does more than build a value.
func Classify(root string, m *testimpact.Map, from, to string) (testimpact.Change, error) {
	c := &classifier{r: &repo{root: root, from: from, to: to}, m: m, dirs: set(m.Dirs), ignored: set(m.Ignored), files: set(m.Files), changed: map[string]bool{}, implicit: set(m.Implicit)}
	if from != m.Commit {
		c.implicit = implicitAt(c.r, m.Dirs)
	}
	fcs, err := c.r.changes()
	if err != nil {
		return testimpact.Change{}, err
	}
	for _, fc := range fcs {
		c.changed[fc.Path] = true
	}
	for _, fc := range fcs {
		if c.ch.All != "" {
			break
		}
		if err := c.file(fc); err != nil {
			return testimpact.Change{}, err
		}
	}
	return c.ch, nil
}

var implicitCache = map[string]map[string]bool{}

// implicitAt reads the interface method names of the covered directories at the revision a diff starts from. It is for replaying old changes
// against a newer map, where the names the map holds include ones declared after the change.
func implicitAt(r *repo, dirs []string) map[string]bool {
	if got, ok := implicitCache[r.from]; ok {
		return got
	}
	out := map[string]bool{}
	implicitCache[r.from] = out
	listed, err := r.git("grep", "-l", "-e", "interface", r.from, "--", "*.go")
	if err != nil {
		return out
	}
	covered := set(dirs)
	for _, l := range strings.Split(strings.TrimSpace(listed), "\n") {
		_, p, _ := strings.Cut(l, ":")
		if !covered[path.Dir(p)] {
			continue
		}
		addInterfaceNames(r, p, out)
	}
	return out
}

func addInterfaceNames(r *repo, p string, out map[string]bool) {
	src, err := r.old(p)
	if err != nil {
		return
	}
	parsed, err := parseGo(p, src)
	if err != nil {
		return
	}
	for _, n := range interfaceMethods(parsed.file) {
		out[n] = true
	}
}

func set(xs []string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}

type classifier struct {
	r        *repo
	m        *testimpact.Map
	ch       testimpact.Change
	dirs     map[string]bool
	ignored  map[string]bool
	files    map[string]bool
	changed  map[string]bool
	implicit map[string]bool
}

func (c *classifier) all(format string, args ...any) {
	if c.ch.All == "" {
		c.ch.All = fmt.Sprintf(format, args...)
	}
}

func (c *classifier) file(fc fileChange) error {
	p := fc.Path
	switch {
	case strings.HasSuffix(p, ".md"):
		return nil
	case p == "go.mod" || p == "go.sum":
		c.all("%s changed", p)
	case strings.HasSuffix(p, ".go"):
		return c.goFile(fc)
	case strings.HasSuffix(p, ".templ"):
		if !c.changed[strings.TrimSuffix(p, ".templ")+"_templ.go"] {
			c.all("%s changed without its generated file", p)
		}
	default:
		c.ch.Paths = append(c.ch.Paths, p)
	}
	return nil
}

func (c *classifier) goFile(fc fileChange) error {
	p, dir := fc.Path, path.Dir(fc.Path)
	switch {
	case strings.HasSuffix(p, "_test.go") && dir != c.m.Dir:
		return nil
	case !c.dirs[dir]:
		if strings.Contains(p, "/testdata/") || strings.HasPrefix(path.Base(dir), "_") {
			c.ch.Paths = append(c.ch.Paths, p)
		}
		return nil
	case c.ignored[p] && !c.touchesConstraint(p):
		return nil
	case !c.files[p] && fc.Status != "A":
		if c.r.from == c.m.Commit {
			c.all("the map has no entry for %s", p)
		}
		return nil
	}
	return c.compare(fc)
}

// touchesConstraint reports whether the diff of a file the build skipped edits a build constraint, which could bring the file in.
func (c *classifier) touchesConstraint(p string) bool {
	out, err := c.r.git("diff", "-U0", "--no-color", c.r.from, "--", p)
	if c.r.to != "" {
		out, err = c.r.git("diff", "-U0", "--no-color", c.r.from, c.r.to, "--", p)
	}
	return err != nil || strings.Contains(out, "go:build") || strings.Contains(out, "+build")
}

type side struct {
	info *fileInfo
	src  []byte
	ok   bool
}

func (c *classifier) load(p string, status string, old bool) (side, error) {
	if (old && status == "A") || (!old && status == "D") {
		return side{}, nil
	}
	read := c.r.new
	if old {
		read = c.r.old
	}
	src, err := read(p)
	if err != nil {
		return side{}, err
	}
	fi, err := scanFile(p, src)
	if err != nil {
		c.all("%s does not parse", p)
		return side{}, nil
	}
	return side{info: fi, src: src, ok: true}, nil
}

func (c *classifier) compare(fc fileChange) error {
	p := fc.Path
	o, err := c.load(p, fc.Status, true)
	if err != nil || c.ch.All != "" {
		return err
	}
	n, err := c.load(p, fc.Status, false)
	if err != nil || c.ch.All != "" {
		return err
	}
	if !c.sameHeader(p, o, n) {
		return nil
	}
	hunks, err := c.r.hunks(p)
	if err != nil {
		return err
	}
	return c.compareScopes(p, o, n, hunks)
}

func (c *classifier) compareScopes(p string, o, n side, hunks []testimpact.Hunk) error {
	olds, news := byKey(o), byKey(n)
	for _, k := range sortedScopeKeys(olds) {
		if err := c.compareScope(p, o, olds[k], news, hunks); err != nil {
			return err
		}
	}
	for _, k := range sortedScopeKeys(news) {
		if _, had := olds[k]; !had {
			c.added(news[k])
		}
	}
	return nil
}

func (c *classifier) compareScope(p string, o side, old scopeInfo, news map[string]scopeInfo, hunks []testimpact.Hunk) error {
	nw, kept := news[old.Key]
	switch {
	case !kept:
		return c.removed(p, o, old)
	case old.Hash != nw.Hash:
		return c.changedScope(p, o, old, nw, hunks)
	}
	return nil
}

// sameHeader checks what a file says outside its declarations. It reports false, after setting All, when that changed in a way the map cannot trace.
func (c *classifier) sameHeader(p string, o, n side) bool {
	switch {
	case o.ok && n.ok && o.info.Header != n.info.Header:
		c.all("the package clause, a compiler directive or a blank import of %s changed", p)
	case o.ok != n.ok && strings.Contains(o.info.orEmpty().Header+n.info.orEmpty().Header, "\n"):
		c.all("%s was added or removed with a build constraint, a directive or a blank import", p)
	default:
		c.checkImports(p, n)
	}
	return c.ch.All == ""
}

func (fi *fileInfo) orEmpty() *fileInfo {
	if fi == nil {
		return &fileInfo{}
	}
	return fi
}

func (c *classifier) checkImports(p string, n side) {
	if !n.ok {
		return
	}
	mod := c.m.Env["module"] + "/"
	for _, imp := range n.info.Imports {
		if dir, ok := strings.CutPrefix(imp, mod); ok && !c.dirs[dir] {
			c.all("%s imports %s, which the map does not cover", p, imp)
			return
		}
	}
}

func byKey(s side) map[string]scopeInfo {
	m := map[string]scopeInfo{}
	if s.ok {
		for _, sc := range s.info.Scopes {
			m[sc.Key] = sc
		}
	}
	return m
}

func sortedScopeKeys(m map[string]scopeInfo) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// risky reports a scope whose change the map cannot follow from the tests that run it.
func risky(sc scopeInfo) string {
	switch {
	case sc.Init:
		return "an init function"
	case sc.Key == "TestMain":
		return "TestMain"
	case sc.Kind == kindDecl && !sc.Inert:
		return "a package-level variable that runs code to get its value"
	case sc.Kind == kindTDecl && !sc.Inert && strings.HasPrefix(sc.Key, "var:_"):
		return "a blank package-level variable that runs code"
	}
	return ""
}

func (c *classifier) removed(p string, o side, sc scopeInfo) error {
	switch {
	case risky(sc) != "":
		c.all("%s removed from %s: %s", sc.Key, p, risky(sc))
	case sc.Method && sc.Kind == kindFunc:
		c.methodChanged(sc, true)
	case sc.Kind == kindTest:
	case sc.Kind == kindFunc:
		return c.span(p, o, sc, nil)
	default:
		c.ch.Names = append(c.ch.Names, named(sc.Declares)...)
	}
	return nil
}

// named drops the blank identifier, which declares nothing anyone can mention.
func named(names []string) []string {
	var out []string
	for _, n := range names {
		if n != "_" {
			out = append(out, n)
		}
	}
	return out
}

// methodChanged handles a method that was added or removed. Code that spells its name finds out through the scopes that mention it.
// Code that never spells it can still call it when an interface declares the name, so such a method sends every test.
func (c *classifier) methodChanged(sc scopeInfo, removed bool) {
	name := sc.Declares[0]
	if dynamicMethods[name] || c.implicit[name] {
		c.all("method %s was added or removed, and an interface declares that name, so code that never names it may call it", sc.Key)
		return
	}
	if removed {
		c.ch.Names = append(c.ch.Names, name)
	}
}

// universe holds the names the language declares for every package. A package-level declaration of one changes what it means to the whole package.
var universe = set(strings.Fields("append cap clear close complex copy delete imag len make max min new panic print println real recover any bool byte comparable complex64 complex128 error float32 float64 int int8 int16 int32 int64 rune string uint uint8 uint16 uint32 uint64 uintptr true false iota nil"))

func shadowsBuiltin(sc scopeInfo) bool {
	if sc.Method {
		return false
	}
	for _, n := range sc.Declares {
		if universe[n] {
			return true
		}
	}
	return false
}

func (c *classifier) added(sc scopeInfo) {
	switch {
	case risky(sc) != "":
		c.all("%s added: %s", sc.Key, risky(sc))
	case sc.Method && sc.Kind == kindFunc:
		c.methodChanged(sc, false)
	case sc.Kind == kindTest:
		c.ch.Tests = append(c.ch.Tests, sc.Test)
	case shadowsBuiltin(sc):
		c.all("%s declares a name that the language already gives a meaning to, which it changes in every file of the package", sc.Key)
	}
}

func (c *classifier) changedScope(p string, o side, old, nw scopeInfo, hunks []testimpact.Hunk) error {
	switch {
	case (old.Struct && nw.Struct) || (old.Interface && nw.Interface):
		c.membersChanged(old, nw)
	case old.Struct != nw.Struct || old.Interface != nw.Interface:
		c.all("%s changed between a struct, an interface or another type", nw.Key)
	case risky(old) != "" || risky(nw) != "":
		c.all("%s changed in %s: %s", nw.Key, p, firstNonEmpty(risky(old), risky(nw)))
	case old.Method != nw.Method:
		c.all("%s changed between a method and a function", nw.Key)
	case nw.Kind == kindTest:
		c.ch.Tests = append(c.ch.Tests, nw.Test)
	case nw.Kind == kindTFunc:
		c.ch.Names = append(c.ch.Names, named(nw.Declares)...)
		c.ch.Names = append(c.ch.Names, named(old.Declares)...)
	case nw.Kind == kindFunc:
		return c.span(p, o, old, hunks)
	default:
		c.ch.Names = append(c.ch.Names, named(nw.Declares)...)
		c.ch.Names = append(c.ch.Names, named(old.Declares)...)
		return c.span(p, o, old, hunks)
	}
	return nil
}

// membersChanged names what a changed struct or interface touches. A struct's layout is seen through its values, and code that makes a value of the type names
// the type, so the type is named, and so is each field or method that was removed or edited. An interface is seen through its methods alone, so only the methods
// that were added, removed or edited are named.
func (c *classifier) membersChanged(old, nw scopeInfo) {
	if nw.Struct {
		c.ch.Names = append(c.ch.Names, nw.Declares[0])
	}
	for f, h := range nw.Fields {
		if was, had := old.Fields[f]; had && was != h {
			c.ch.Names = append(c.ch.Names, f)
		}
	}
	for f := range old.Fields {
		if _, kept := nw.Fields[f]; !kept {
			c.ch.Names = append(c.ch.Names, f)
		}
	}
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// span adds the changed lines of a scope. They are the lines of the old file the diff touches, less blank lines and comments, and the whole scope
// when the diff leaves none (a removed function) or when a line cannot be carried to the commit the map was built at.
func (c *classifier) span(p string, o side, sc scopeInfo, hunks []testimpact.Hunk) error {
	lines := codeLines(o.src, sc, hunks)
	if len(lines) == 0 {
		lines = rangeLines(sc.Start, sc.End)
	}
	if c.r.from != c.m.Commit {
		var err error
		if lines, err = c.carry(p, sc, lines); err != nil {
			return err
		}
	}
	c.ch.Spans = append(c.ch.Spans, toSpans(p, lines)...)
	return nil
}

// carry moves old lines to the numbering of the commit the map was built at. A line that cannot move sends the whole scope, as the map has it.
func (c *classifier) carry(p string, sc scopeInfo, lines []int) ([]int, error) {
	hs, err := c.r.hunksBetween(c.r.from, c.m.Commit, p)
	if err != nil {
		return c.wholeInMap(p, sc, nil)
	}
	var out []int
	for _, l := range lines {
		t, ok := testimpact.Translate(hs, l)
		if !ok {
			return c.wholeInMap(p, sc, nil)
		}
		out = append(out, t)
	}
	return out, nil
}

func (c *classifier) wholeInMap(p string, sc scopeInfo, _ []int) ([]int, error) {
	for _, ms := range c.m.Scopes {
		if c.m.Files[ms.File] == p && ms.Key == sc.Key {
			return rangeLines(ms.Start, ms.End), nil
		}
	}
	return nil, nil
}

func rangeLines(s, e int) []int {
	out := make([]int, 0, e-s+1)
	for l := s; l <= e; l++ {
		out = append(out, l)
	}
	return out
}

func codeLines(src []byte, sc scopeInfo, hunks []testimpact.Hunk) []int {
	text := strings.Split(string(src), "\n")
	seen := map[int]bool{}
	var out []int
	for _, h := range hunks {
		for _, l := range h.OldLines() {
			if l >= sc.Start && l <= sc.End && !seen[l] && l-1 < len(text) && isCode(text[l-1]) {
				seen[l] = true
				out = append(out, l)
			}
		}
	}
	sort.Ints(out)
	return out
}

func isCode(line string) bool {
	switch t := strings.TrimSpace(line); t {
	case "", ")", "var (", "const (", "type (", "import (":
		return false
	default:
		return !strings.HasPrefix(t, "//")
	}
}

func toSpans(p string, lines []int) []testimpact.Span {
	var out []testimpact.Span
	sort.Ints(lines)
	for _, l := range lines {
		if n := len(out); n > 0 && out[n-1].End >= l-1 {
			out[n-1].End = max(out[n-1].End, l)
			continue
		}
		out = append(out, testimpact.Span{File: p, Start: l, End: l})
	}
	return out
}
