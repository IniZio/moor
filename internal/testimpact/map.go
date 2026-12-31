// Package testimpact selects the tests a change can affect from a map that records, for each test, the source regions it ran.
//
// The package knows nothing about a language. A collector for one ecosystem fills a Map (the gotest package does it for Go),
// a classifier turns a diff into a Change, and Select intersects the two. A Change it cannot judge must say so with Change.All,
// which selects everything.
package testimpact

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Format is bumped when the layout of a Map changes, and a map of another format is not used.
const Format = 3

// Map is what one test package's tests covered at one commit.
type Map struct {
	Format     int               `json:"format"`
	Commit     string            `json:"commit"`
	Target     string            `json:"target"`
	Dir        string            `json:"dir"`
	Env        map[string]string `json:"env"`
	BuildSec   float64           `json:"build_sec"`
	CollectSec float64           `json:"collect_sec"`
	Dirs       []string          `json:"dirs"`
	Ignored    []string          `json:"ignored"`
	Files      []string          `json:"files"`
	Regions    Regions           `json:"regions"`
	Scopes     []Scope           `json:"scopes"`
	Names      []string          `json:"names"`
	// Implicit holds method names that code can call without spelling them, because an interface it uses declares them.
	Implicit []string `json:"implicit"`
	Lits     []string `json:"lits"`
	Tests    []Test   `json:"tests"`
}

// Regions are the units of coverage, stored as three parallel columns: the index of the file in Map.Files and the first and last line.
type Regions struct {
	File  []int `json:"file"`
	Start []int `json:"start"`
	End   []int `json:"end"`
}

// Len is the number of regions.
func (r Regions) Len() int { return len(r.File) }

// Scope is a named part of a source file: a function, a declaration, a test. Regions inside it belong to it.
type Scope struct {
	File int    `json:"file"`
	Kind string `json:"kind"`
	Key  string `json:"key"`
	// Start and End are the first and last line.
	Start int `json:"start"`
	End   int `json:"end"`
	// Test names the test this scope is, when it is one.
	Test string `json:"test,omitempty"`
	// Declares indexes Map.Names. A scope that Propagates passes a change of its own on to the scopes that mention what it declares.
	// Uses holds pairs of a name (an index of Map.Names) and the line it is mentioned on.
	Declares  []int `json:"declares,omitempty"`
	Uses      []int `json:"uses,omitempty"`
	Propagate bool  `json:"propagate,omitempty"`
	// LitUses holds pairs of a path-like string (an index of Map.Lits) and its line. Inputs are repository paths the scope consumes, such as embedded files.
	LitUses []int    `json:"lit_uses,omitempty"`
	Inputs  []string `json:"inputs,omitempty"`
}

// Test is one test and the regions it ran, as a bit set over Map.Regions.
type Test struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Ms     int    `json:"ms"`
	Cover  string `json:"cover"`
}

// Test statuses. Only a pass has coverage worth trusting, so any other test is always selected.
const (
	StatusPass = "pass"
	StatusFail = "fail"
	StatusSkip = "skip"
)

// Write saves the map as gzip-compressed JSON, through a temporary file so a reader never sees half of it.
func (m *Map) Write(path string) error {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if err := json.NewEncoder(zw).Encode(m); err != nil {
		return fmt.Errorf("encode map: %w", err)
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("compress map: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create map folder: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".map-*")
	if err != nil {
		return fmt.Errorf("create map file: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, werr := tmp.Write(buf.Bytes())
	if cerr := tmp.Close(); werr != nil || cerr != nil {
		return fmt.Errorf("write map: %w", errors.Join(werr, cerr))
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("save map: %w", err)
	}
	return nil
}

// Read loads a map written by Write and refuses one of another format.
func Read(path string) (*Map, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open map: %w", err)
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("read map %s: %w", path, err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		return nil, fmt.Errorf("read map %s: %w", path, err)
	}
	var m Map
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse map %s: %w", path, err)
	}
	if m.Format != Format {
		return nil, fmt.Errorf("map %s has format %d, this tool reads %d", path, m.Format, Format)
	}
	return &m, nil
}

// NewCover packs the regions a test ran into the bit set a Test stores.
func NewCover(regions int, ran []int) string {
	bits := make([]byte, (regions+7)/8)
	for _, r := range ran {
		bits[r/8] |= 1 << (r % 8)
	}
	return base64.StdEncoding.EncodeToString(bits)
}

func decodeCover(s string) []byte {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil
	}
	return b
}
