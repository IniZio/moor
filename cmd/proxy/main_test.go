package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTreeBytesIsTheSumOfTheSizesOfTheFilesUnderTheFolder(t *testing.T) {
	dir := t.TempDir()
	for name, size := range map[string]int{"a.txt": 3, "b.txt": 5, "sub/c.txt": 7} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := treeBytes(dir); got != 15 {
		t.Errorf("treeBytes is %d, want 15", got)
	}
}
