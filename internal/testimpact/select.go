package testimpact

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// Span is a run of lines in one file, numbered as in the commit the map was built at.
type Span struct {
	File       string
	Start, End int
}

// Change is what a classifier found out about a diff.
type Change struct {
	// All, when it is not empty, says why no narrower answer is safe, and every test is selected.
	All string
	// Spans are the changed lines of source files the map knows.
	Spans []Span
	// Names are declared names whose meaning changed: a constant, a type, a variable, a test helper.
	Names []string
	// Paths are changed files that are not source, such as test data or a template.
	Paths []string
	// Tests are tests that are new or changed themselves, and may not be in the map.
	Tests []string
}

// Options tune a selection.
type Options struct {
	// ByScope selects every test that ran any part of a scope a changed line lies in, not only the tests that ran the changed lines.
	ByScope bool
	// Explain fills Selection.Why with the changes that select the most tests.
	Explain bool
}

// Selection is the tests to run.
type Selection struct {
	All    bool
	Reason string
	// Run holds the names of the tests to run, sorted. It is empty when All is set.
	Run []string
	// Total is the number of tests in the map. New counts selected tests the map does not know. Unproven counts selected tests that did not pass when the map was built.
	Total, New, Unproven int
	// Why lists, for Options.Explain, each change with the number of tests it selects alone, the largest first.
	Why []string
}

// Count is the number of tests Select asks to run.
func (s Selection) Count() int {
	if s.All {
		return s.Total
	}
	return len(s.Run)
}

type index struct {
	m       *Map
	fileID  map[string]int
	testID  map[string]int
	nameID  map[string]int
	regions [][]int
	scopes  [][]int
	bits    [][]byte
	uses    [][]use
}

// use is a mention of a name: the scope it is in and the line.
type use struct{ scope, line int }

func newIndex(m *Map) *index {
	ix := &index{m: m, fileID: map[string]int{}, testID: map[string]int{}, nameID: map[string]int{}}
	for i, f := range m.Files {
		ix.fileID[f] = i
	}
	for i, n := range m.Names {
		ix.nameID[n] = i
	}
	ix.regions = make([][]int, len(m.Files))
	for r, f := range m.Regions.File {
		ix.regions[f] = append(ix.regions[f], r)
	}
	ix.scopes = make([][]int, len(m.Files))
	ix.uses = make([][]use, len(m.Names))
	for s, sc := range m.Scopes {
		ix.scopes[sc.File] = append(ix.scopes[sc.File], s)
		for i := 0; i+1 < len(sc.Uses); i += 2 {
			ix.uses[sc.Uses[i]] = append(ix.uses[sc.Uses[i]], use{s, sc.Uses[i+1]})
		}
	}
	for i, t := range m.Tests {
		ix.testID[t.Name] = i
		ix.bits = append(ix.bits, decodeCover(t.Cover))
	}
	return ix
}

func (ix *index) ran(test, region int) bool {
	b := ix.bits[test]
	return region/8 < len(b) && b[region/8]&(1<<(region%8)) != 0
}

func (ix *index) regionsAt(file, line int) []int {
	var out []int
	for _, r := range ix.regions[file] {
		if ix.m.Regions.Start[r] <= line && line <= ix.m.Regions.End[r] {
			out = append(out, r)
		}
	}
	return out
}

func (ix *index) scopeAt(file, line int) (int, bool) {
	for _, s := range ix.scopes[file] {
		if sc := ix.m.Scopes[s]; sc.Start <= line && line <= sc.End {
			return s, true
		}
	}
	return 0, false
}

func (ix *index) regionsIn(s int) []int {
	sc := ix.m.Scopes[s]
	var out []int
	for _, r := range ix.regions[sc.File] {
		if st := ix.m.Regions.Start[r]; sc.Start <= st && st <= sc.End {
			out = append(out, r)
		}
	}
	return out
}

type picker struct {
	ix     *index
	opt    Options
	tests  map[int]bool
	done   map[int]bool
	names  map[int]bool
	queue  []int
	reason string
}

func (p *picker) region(r int) {
	for t := range p.ix.m.Tests {
		if p.ix.ran(t, r) {
			p.tests[t] = true
		}
	}
}

func (p *picker) name(n int) {
	if !p.names[n] {
		p.names[n] = true
		p.queue = append(p.queue, n)
	}
}

// scope marks everything in a scope as changed: the tests that ran any of it, the test it is, and the names it passes on.
func (p *picker) scope(s int) {
	if p.done[s] {
		return
	}
	p.done[s] = true
	sc := p.ix.m.Scopes[s]
	if t, ok := p.ix.testID[sc.Test]; ok && sc.Test != "" {
		p.tests[t] = true
	}
	for _, r := range p.ix.regionsIn(s) {
		p.region(r)
	}
	if sc.Propagate {
		for _, n := range sc.Declares {
			p.name(n)
		}
	}
}

func (p *picker) line(file, line int) {
	rs := p.ix.regionsAt(file, line)
	s, inScope := p.ix.scopeAt(file, line)
	switch {
	case inScope && (p.opt.ByScope || len(rs) == 0):
		p.scope(s)
	case len(rs) > 0:
		for _, r := range rs {
			p.region(r)
		}
		if inScope && p.ix.m.Scopes[s].Propagate {
			p.scope(s)
		}
	default:
		p.reason = "a changed line of " + p.ix.m.Files[file] + " lies in no scope the map knows"
	}
}

func (p *picker) span(sp Span) {
	f, ok := p.ix.fileID[sp.File]
	if !ok {
		p.reason = "the map has no entry for " + sp.File
		return
	}
	for l := sp.Start; l <= sp.End; l++ {
		p.line(f, l)
	}
}

func litMatches(lit string, ancestors []string) bool {
	for strings.HasPrefix(lit, "./") || strings.HasPrefix(lit, "../") {
		lit = lit[strings.Index(lit, "/")+1:]
	}
	lit = strings.TrimSuffix(lit, "/")
	if len(lit) < 3 {
		return false
	}
	for _, a := range ancestors {
		if a == lit || strings.HasSuffix(a, "/"+lit) {
			return true
		}
	}
	return false
}

func ancestorsOf(p string) []string {
	var out []string
	for p != "." && p != "/" && p != "" {
		out = append(out, p)
		p = path.Dir(p)
	}
	return out
}

func inputMatches(pattern, file string) bool {
	if ok, _ := path.Match(pattern, file); ok {
		return true
	}
	return strings.HasPrefix(file, strings.TrimSuffix(pattern, "/")+"/")
}

func (p *picker) litHits(paths []string) map[int]bool {
	hit := map[int]bool{}
	for i, lit := range p.ix.m.Lits {
		for _, f := range paths {
			if litMatches(lit, ancestorsOf(f)) {
				hit[i] = true
			}
		}
	}
	return hit
}

func inputsMatch(sc Scope, paths []string) bool {
	for _, in := range sc.Inputs {
		for _, f := range paths {
			if inputMatches(in, f) {
				return true
			}
		}
	}
	return false
}

// use marks a mention as changed. In a function, only the tests that ran the line of the mention are affected; elsewhere the whole scope is.
func (p *picker) use(u use) {
	sc := p.ix.m.Scopes[u.scope]
	rs := p.ix.regionsAt(sc.File, u.line)
	if p.opt.ByScope || sc.Propagate || sc.Test != "" || len(rs) == 0 {
		p.scope(u.scope)
		return
	}
	for _, r := range rs {
		p.region(r)
	}
}

// paths marks the scopes that read a changed non-source file: by a path they spell out, by an input they declare, or by walking directories.
func (p *picker) paths(paths []string) {
	if len(paths) == 0 {
		return
	}
	lits := p.litHits(paths)
	for s, sc := range p.ix.m.Scopes {
		if inputsMatch(sc, paths) {
			p.scope(s)
		}
		for i := 0; i+1 < len(sc.LitUses); i += 2 {
			if lits[sc.LitUses[i]] {
				p.use(use{s, sc.LitUses[i+1]})
			}
		}
	}
	if n, ok := p.ix.nameID[WalkName]; ok {
		p.name(n)
	}
}

// WalkName is the pseudo-name a collector gives a scope that reads files it does not name, such as one that walks a directory.
const WalkName = "@walk"

func (p *picker) closure() {
	for len(p.queue) > 0 {
		n := p.queue[0]
		p.queue = p.queue[1:]
		for _, u := range p.ix.uses[n] {
			p.use(u)
		}
	}
}

// Select returns the tests a change can affect. A test is selected when it ran a changed line, is new or changed itself, reads a changed file,
// mentions a name that changed, or did not pass when the map was built, since its coverage proves nothing.
func (m *Map) Select(ch Change, opt Options) Selection {
	ix := newIndex(m)
	sel := Selection{Total: len(m.Tests)}
	if ch.All != "" {
		return Selection{All: true, Reason: ch.All, Total: sel.Total}
	}
	p := &picker{ix: ix, opt: opt, tests: map[int]bool{}, done: map[int]bool{}, names: map[int]bool{}}
	for _, sp := range ch.Spans {
		p.span(sp)
	}
	for _, n := range ch.Names {
		if id, ok := ix.nameID[n]; ok {
			p.name(id)
		}
	}
	p.paths(ch.Paths)
	p.closure()
	if p.reason != "" {
		return Selection{All: true, Reason: p.reason, Total: sel.Total}
	}
	out := p.finish(ch, sel)
	if opt.Explain {
		out.Why = m.explain(ch, opt)
	}
	return out
}

func (p *picker) finish(ch Change, sel Selection) Selection {
	run := map[string]bool{}
	for t, tt := range p.ix.m.Tests {
		if p.tests[t] {
			run[tt.Name] = true
		} else if tt.Status != StatusPass {
			run[tt.Name] = true
			sel.Unproven++
		}
	}
	for _, n := range ch.Tests {
		if _, known := p.ix.testID[n]; !known {
			sel.New++
		}
		run[n] = true
	}
	for n := range run {
		sel.Run = append(sel.Run, n)
	}
	sort.Strings(sel.Run)
	return sel
}

// ScopeCoverage counts, for each scope, the tests that ran any region of it.
func (m *Map) ScopeCoverage() []int {
	ix := newIndex(m)
	owner := make([]int, m.Regions.Len())
	for r := range owner {
		owner[r] = -1
		if s, ok := ix.scopeAt(m.Regions.File[r], m.Regions.Start[r]); ok {
			owner[r] = s
		}
	}
	count := make([]int, len(m.Scopes))
	seen := make([]int, len(m.Scopes))
	for t := range m.Tests {
		for r, s := range owner {
			if s >= 0 && seen[s] != t+1 && ix.ran(t, r) {
				seen[s] = t + 1
				count[s]++
			}
		}
	}
	return count
}

// explain selects with each part of a change alone and reports how many tests each part brings.
func (m *Map) explain(ch Change, opt Options) []string {
	opt.Explain = false
	type item struct {
		what string
		n    int
	}
	var items []item
	count := func(what string, part Change) {
		items = append(items, item{what, len(m.Select(part, opt).Run)})
	}
	for _, sp := range ch.Spans {
		count(fmt.Sprintf("lines %s:%d-%d", sp.File, sp.Start, sp.End), Change{Spans: []Span{sp}})
	}
	for _, n := range ch.Names {
		count("name "+n, Change{Names: []string{n}})
	}
	for _, p := range ch.Paths {
		count("file "+p, Change{Paths: []string{p}})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].n > items[j].n })
	var out []string
	for i := 0; i < len(items) && i < 8; i++ {
		out = append(out, fmt.Sprintf("%5d %s", items[i].n, items[i].what))
	}
	return out
}
