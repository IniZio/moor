// Package sharetest is a desk's share held in memory, for the fake hosts of tests.
package sharetest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// Share is the files of every desk, by their path on the desk. Its zero value holds none.
type Share struct {
	mu        sync.Mutex
	files     map[string]string
	deadlines map[string]time.Time
}

// Deadline is the deadline of the last list or read of p, zero when it had none.
func (s *Share) Deadline(p string) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deadlines[p]
}

func (s *Share) called(ctx context.Context, p string) {
	if s.deadlines == nil {
		s.deadlines = map[string]time.Time{}
	}
	s.deadlines[p], _ = ctx.Deadline()
}

// Put writes body at file. A file that ends in / is an empty folder.
func (s *Share) Put(file, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.files == nil {
		s.files = map[string]string{}
	}
	s.files[file] = body
}

// ShareFiles lists the file at p, or the files below the folder p, as a desk's host does.
func (s *Share) ShareFiles(ctx context.Context, _, p string) (wire.ResultScanned, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.called(ctx, p)
	if !strings.HasPrefix(p, "/share/") {
		return wire.ResultScanned{}, fmt.Errorf("%w: %s is not below /share", domain.ErrRefused, p)
	}
	p = path.Clean(p)
	if body, ok := s.files[p]; ok {
		return wire.ResultScanned{Dir: path.Dir(p), Files: []wire.SharedFile{shared(path.Base(p), body)}}, nil
	}
	got := wire.ResultScanned{Dir: p, Files: []wire.SharedFile{}}
	found := false
	for name, body := range s.files {
		rel, ok := strings.CutPrefix(name, p+"/")
		found = found || ok
		if ok && rel != "" && !strings.HasSuffix(rel, "/") {
			got.Files = append(got.Files, shared(rel, body))
		}
	}
	if !found {
		return wire.ResultScanned{}, fmt.Errorf("%w: there is nothing at %s on the desk", domain.ErrRefused, p)
	}
	slices.SortFunc(got.Files, func(a, b wire.SharedFile) int { return strings.Compare(a.Path, b.Path) })
	return got, nil
}

// OpenShare reads the file at p.
func (s *Share) OpenShare(ctx context.Context, _, p string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.called(ctx, p)
	body, ok := s.files[path.Clean(p)]
	if !ok {
		return nil, fmt.Errorf("%w: %s is no file below /share", domain.ErrRefused, p)
	}
	return io.NopCloser(strings.NewReader(body)), nil
}

// DeskFiles lists the files below dir whose paths from it match pattern, as a desk's host does.
func (s *Share) DeskFiles(ctx context.Context, _, dir, pattern string) ([]wire.SharedFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.called(ctx, dir)
	files := []wire.SharedFile{}
	for name, body := range s.files {
		rel, ok := strings.CutPrefix(name, dir+"/")
		if match, _ := path.Match(pattern, rel); ok && match {
			files = append(files, shared(rel, body))
		}
	}
	slices.SortFunc(files, func(a, b wire.SharedFile) int { return strings.Compare(a.Path, b.Path) })
	return files, nil
}

// OpenDesk reads the file at p below dir.
func (s *Share) OpenDesk(ctx context.Context, _, dir, p string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.called(ctx, dir+"/"+p)
	body, ok := s.files[dir+"/"+p]
	if !ok || !fs.ValidPath(p) {
		return nil, fmt.Errorf("%w: %s is no file below %s", domain.ErrRefused, p, dir)
	}
	return io.NopCloser(strings.NewReader(body)), nil
}

// PutDesk writes body at p below dir.
func (s *Share) PutDesk(ctx context.Context, _, dir, p string, body []byte) error {
	if !fs.ValidPath(p) || p == "." {
		return fmt.Errorf("%w: %s is no file below %s", domain.ErrRefused, p, dir)
	}
	s.Put(dir+"/"+p, string(body))
	return nil
}

// File is the body of the file at p, false when there is none.
func (s *Share) File(p string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	body, ok := s.files[p]
	return body, ok
}

func shared(rel, body string) wire.SharedFile {
	sum := sha256.Sum256([]byte(body))
	return wire.SharedFile{Path: rel, Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:])}
}

// ClearShare removes every file below /share but those of the Boxes' command records.
func (s *Share) ClearShare(context.Context, string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	keep := path.Dir(domain.ExecDir(domain.MainBox)) + "/"
	for name := range s.files {
		if strings.HasPrefix(name, "/share/") && !strings.HasPrefix(name, keep) {
			delete(s.files, name)
		}
	}
	return nil
}
