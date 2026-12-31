package gotest

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"

	"github.com/IniZio/moor/internal/testimpact"
)

func runtimeCPUs() int { return runtime.NumCPU() }

// fillScopes parses the files the map covers and stores their scopes. A name is kept in the map only when a changed scope can pass it on.
func fillScopes(m *testimpact.Map, root string, files []string) error {
	infos := make([]*fileInfo, len(files))
	declared := map[string]bool{testimpact.WalkName: true}
	implicit := map[string]bool{}
	for i, f := range files {
		fi, err := readScopes(root, f)
		if err != nil {
			return err
		}
		infos[i] = fi
		noteNames(fi, declared, implicit)
	}
	m.Files = files
	m.Implicit = keys(implicit)
	m.Names = keys(declared)
	tab := newTables(m.Names)
	for i, fi := range infos {
		for _, sc := range fi.Scopes {
			m.Scopes = append(m.Scopes, tab.scope(i, sc))
		}
	}
	m.Lits = tab.lits
	return nil
}

func readScopes(root, f string) (*fileInfo, error) {
	src, err := os.ReadFile(filepath.Join(root, f))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", f, err)
	}
	return scanFile(f, src)
}

func noteNames(fi *fileInfo, declared, implicit map[string]bool) {
	for _, n := range fi.Implicit {
		implicit[n] = true
	}
	for _, sc := range fi.Scopes {
		if !propagates(sc.Kind) {
			continue
		}
		for _, n := range sc.Declares {
			declared[n] = true
		}
	}
}

func propagates(kind string) bool { return kind == kindDecl || kind == kindTFunc || kind == kindTDecl }

type tables struct {
	names map[string]int
	litID map[string]int
	lits  []string
}

func newTables(names []string) *tables {
	t := &tables{names: map[string]int{}, litID: map[string]int{}}
	for i, n := range names {
		t.names[n] = i
	}
	return t
}

func (t *tables) scope(file int, sc scopeInfo) testimpact.Scope {
	out := testimpact.Scope{File: file, Kind: sc.Kind, Key: sc.Key, Start: sc.Start, End: sc.End, Test: sc.Test, Inputs: sc.Inputs, Propagate: propagates(sc.Kind)}
	if out.Propagate {
		own := sc.Declares
		if sc.Interface {
			own = own[:1]
		}
		out.Declares = t.nameIDs(own)
	}
	drop := set(sc.Declares)
	for _, m := range sc.Mentions {
		if id, ok := t.names[m.Name]; ok && !drop[m.Name] {
			out.Uses = append(out.Uses, id, m.Line)
		}
	}
	for _, l := range sc.Lits {
		id, ok := t.litID[l.Name]
		if !ok {
			id = len(t.lits)
			t.litID[l.Name] = id
			t.lits = append(t.lits, l.Name)
		}
		out.LitUses = append(out.LitUses, id, l.Line)
	}
	return out
}

func (t *tables) nameIDs(names []string) []int {
	var ids []int
	for _, n := range names {
		if id, ok := t.names[n]; ok {
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)
	return ids
}

// fill copies the regions and what each test ran into the map. Regions of files the map holds no scopes for are dropped.
func (r *runner) fill(m *testimpact.Map) {
	fileID := map[string]int{}
	for i, f := range m.Files {
		fileID[f] = i
	}
	remap := make([]int, len(r.regionFile))
	for i, f := range r.regionFile {
		id, ok := fileID[f]
		if !ok {
			remap[i] = -1
			continue
		}
		remap[i] = m.Regions.Len()
		m.Regions.File = append(m.Regions.File, id)
		m.Regions.Start = append(m.Regions.Start, r.regionStart[i])
		m.Regions.End = append(m.Regions.End, r.regionEnd[i])
	}
	for i, t := range r.tests {
		var ran []int
		for _, id := range r.covered[i] {
			if remap[id] >= 0 {
				ran = append(ran, remap[id])
			}
		}
		t.Cover = testimpact.NewCover(m.Regions.Len(), ran)
		m.Tests = append(m.Tests, t)
	}
}
