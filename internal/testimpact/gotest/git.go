package gotest

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/IniZio/moor/internal/testimpact"
)

type fileChange struct{ Status, Path string }

// repo reads a repository: two revisions, or one revision and the working tree when to is empty.
type repo struct {
	root     string
	from, to string
}

func (r *repo) git(args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", r.root}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

// changes lists the files that differ between the two sides, with their git status letters (A, M, D). Untracked files count as added.
func (r *repo) changes() ([]fileChange, error) {
	args := []string{"diff", "--name-status", "--no-renames", r.from}
	if r.to != "" {
		args = append(args, r.to)
	}
	out, err := r.git(append(args, "--")...)
	if err != nil {
		return nil, err
	}
	var fcs []fileChange
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if st, p, ok := strings.Cut(l, "\t"); ok {
			fcs = append(fcs, fileChange{st[:1], p})
		}
	}
	if r.to != "" {
		return fcs, nil
	}
	un, err := r.git("ls-files", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	for _, p := range strings.Fields(un) {
		fcs = append(fcs, fileChange{"A", p})
	}
	return fcs, nil
}

func (r *repo) old(p string) ([]byte, error) {
	out, err := r.git("show", r.from+":"+p)
	return []byte(out), err
}

func (r *repo) new(p string) ([]byte, error) {
	if r.to == "" {
		b, err := os.ReadFile(filepath.Join(r.root, p))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", p, err)
		}
		return b, nil
	}
	out, err := r.git("show", r.to+":"+p)
	return []byte(out), err
}

func (r *repo) hunks(p string) ([]testimpact.Hunk, error) {
	args := []string{"diff", "-U0", "--no-color", "--no-renames", r.from}
	if r.to != "" {
		args = append(args, r.to)
	}
	out, err := r.git(append(args, "--", p)...)
	if err != nil {
		return nil, err
	}
	return testimpact.ParseHunks(out), nil
}

// hunksBetween is the diff of one file between two revisions.
func (r *repo) hunksBetween(a, b, p string) ([]testimpact.Hunk, error) {
	out, err := r.git("diff", "-U0", "--no-color", "--no-renames", a, b, "--", p)
	if err != nil {
		return nil, err
	}
	return testimpact.ParseHunks(out), nil
}
