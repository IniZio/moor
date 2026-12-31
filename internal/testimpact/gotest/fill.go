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
		src, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			return fmt.Errorf("read %s: %w", f, err)
		}
		if infos[i], err = scanFile(f, src); err != nil {
			return err
		}
		for _, n := range infos[i].Implicit {
			implicit[n] = true
		}
		for _, sc := range infos[i].Scopes {
			if propagates(sc.Kind) {
				for _, n := range sc.Declares {
					declared[n] = true
				}
			}
		}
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

func propagates(kind string) bool { return kind == kindDecl || kind == kindTFunc || kind == kindTDecl }

type tables struct {
	names   map[string]int
	litID   map[string]int
	lits    []string
	hasName func(string) bool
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
	out.Mentions = t.nameIDs(without(sc.Mentions, sc.Declares))
	for _, l := range sc.Lits {
		id, ok := t.litID[l]
		if !ok {
			id = len(t.lits)
			t.litID[l] = id
			t.lits = append(t.lits, l)
		}
		out.Lits = append(out.Lits, id)
	}
	return out
}

// without drops the names a scope declares from what it mentions, so that a scope is not reached by the name it is the definition of.
func without(names, own []string) []string {
	drop := set(own)
	var out []string
	for _, n := range names {
		if !drop[n] {
			out = append(out, n)
		}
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
