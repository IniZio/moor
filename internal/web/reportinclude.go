package web

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/IniZio/moor/internal/domain"
)

// drawReport is the markdown report md, a file among m, drawn as a page in the task's words, with each declared table it
// includes by a line ![[name]] drawn in that line's place from the files beside it, as the publish drew it. A report
// whose tables no longer fit what the task declares is drawn as written.
func (s *server) drawReport(ctx context.Context, id domain.TaskID, m domain.ResultManifest, md []byte) ([]byte, error) {
	words, err := s.deps.Results.ResultWords(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("the words of task %s: %w", id, err)
	}
	declared, err := s.deps.Results.Outputs(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("the outputs of task %s: %w", id, err)
	}
	has := func(p string) bool { _, ok := m.File(p); return ok }
	doc, included, err := declared.Expand(string(md), has, func(p string) ([]byte, error) { return s.tableFile(ctx, id, m, p) })
	switch {
	case errors.Is(err, domain.ErrBadOutput):
		return reportHTML(md, words), nil
	case err != nil:
		return nil, fmt.Errorf("draw the report of task %s: %w", id, err)
	case len(included) == 0:
		return reportHTML(md, words), nil
	}
	return reportHTML([]byte(doc), words), nil
}

// tableFile reads the table at path among m, up to the cap a table has.
func (s *server) tableFile(ctx context.Context, id domain.TaskID, m domain.ResultManifest, path string) ([]byte, error) {
	f, _ := m.File(path)
	body, err := s.deps.Results.Read(ctx, id, f, domain.BlobRange{})
	if err != nil {
		return nil, fmt.Errorf("read %s of task %s: %w", path, id, err)
	}
	defer func() { _ = body.Close() }()
	data, err := io.ReadAll(io.LimitReader(body, domain.MaxTableBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s of task %s: %w", path, id, err)
	}
	return data, nil
}
