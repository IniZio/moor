package task

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/IniZio/moor/internal/domain"
)

// checkDeclared is checkPublish for a task that declares its outputs: the publish names one of them, or the main one, and
// fits its type. A table or a record is read from its entry and drawn as the version's summary; a page or a file keeps
// its summary as cleaned, and no case table in it is read.
func (s *Service) checkDeclared(ctx context.Context, id domain.TaskID, in PublishInput) (PublishInput, error) {
	d := in.Declared
	if in.Manifest != nil {
		if err := s.held(ctx, id, *in.Manifest); err != nil {
			return in, err
		}
	}
	published, err := s.publishedOutputs(ctx, id)
	if err != nil {
		return in, err
	}
	output := d.Main()
	if o, ok := d.Output(in.Output); ok {
		output = o
	}
	entry, has := manifestEntry(in.Manifest)
	data, err := s.tableData(ctx, id, output, in.Manifest)
	if err != nil {
		return in, err
	}
	checked, err := d.Check(in.Output, entry, data, has, published)
	if err != nil {
		return in, fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	in.Output = output.Name()
	if output.Type() == domain.OutputPage && in.Report {
		return s.expandReport(ctx, id, in, has)
	}
	return cleanDeclared(in, checked)
}

// expandReport draws each declared table the report includes by a line ![[name]] in that line's place, so the text kept
// is the page as a person reads it, and keeps each table for the version of its own output the publish also makes. A
// table that does not fit its columns refuses the whole publish. A report that includes none is cleaned as before.
func (s *Service) expandReport(ctx context.Context, id domain.TaskID, in PublishInput, has func(string) bool) (PublishInput, error) {
	read := func(p string) ([]byte, error) { return s.fileData(ctx, id, *in.Manifest, p) }
	doc, included, err := in.Declared.Expand(in.Summary, has, read)
	switch {
	case errors.Is(err, domain.ErrBadOutput), errors.Is(err, ErrBadInput):
		return in, fmt.Errorf("%w: %w", ErrBadInput, err)
	case err != nil:
		return in, fmt.Errorf("task %s: %w", id, err)
	}
	in.Summary, in.included = doc, included
	return in, nil
}

// publishedOutputs lists the output name of every version the task has, in order.
func (s *Service) publishedOutputs(ctx context.Context, id domain.TaskID) ([]string, error) {
	versions, err := s.store.Versions(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("load versions of %s: %w", id, err)
	}
	var published []string
	for _, v := range versions {
		published = append(published, v.Output)
	}
	return published, nil
}

// manifestEntry is the entry file of m and a test for whether m holds a path. With no manifest the entry is
// index.html and nothing is held.
func manifestEntry(m *domain.ResultManifest) (string, func(string) bool) {
	if m == nil {
		return "index.html", func(string) bool { return false }
	}
	return m.Entry, func(p string) bool { _, ok := m.File(p); return ok }
}

// tableData reads the entry of m when output is a table or a record and the publish brings files, else nothing.
func (s *Service) tableData(ctx context.Context, id domain.TaskID, output domain.DeclaredOutput, m *domain.ResultManifest) ([]byte, error) {
	if m == nil || (output.Type() != domain.OutputTable && output.Type() != domain.OutputRecord) {
		return nil, nil
	}
	return s.entryData(ctx, id, *m)
}

// cleanDeclared settles the summary of a checked publish: a drawn table or record is the summary, any other is cleaned
// as the publish says.
func cleanDeclared(in PublishInput, checked domain.Checked) (PublishInput, error) {
	if checked.Drawn != "" {
		in.Summary, in.Report = checked.Drawn, true
		return in, nil
	}
	cleaner := domain.CleanSummary
	if in.Report {
		cleaner = domain.CleanReport
	}
	clean, err := cleaner(in.Summary)
	if err != nil {
		return in, fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	in.Summary = clean
	return in, nil
}

// entryData reads the entry of m from the blob store, for a file the publish says is a table.
func (s *Service) entryData(ctx context.Context, id domain.TaskID, m domain.ResultManifest) ([]byte, error) {
	return s.fileData(ctx, id, m, m.Entry)
}

// fileData reads the file of m at path from the blob store, for a table. A file over the cap is refused without being
// read.
func (s *Service) fileData(ctx context.Context, id domain.TaskID, m domain.ResultManifest, path string) ([]byte, error) {
	f, _ := m.File(path)
	if f.Size > domain.MaxTableBytes {
		return nil, fmt.Errorf("%w: %w: %s is %d bytes, over the cap of %d: publish fewer rows or shorter cells", ErrBadInput, domain.ErrBadOutput, f.Path, f.Size, domain.MaxTableBytes)
	}
	body, err := s.cfg.Blobs.Get(ctx, domain.ResultBlobKey(id, f.Sum), domain.BlobRange{})
	if err != nil {
		return nil, fmt.Errorf("task %s: read %s from the blob store: %w", id, f.Path, err)
	}
	defer func() { _ = body.Close() }()
	data, err := io.ReadAll(io.LimitReader(body, domain.MaxTableBytes+1))
	if err != nil {
		return nil, fmt.Errorf("task %s: read %s from the blob store: %w", id, f.Path, err)
	}
	return data, nil
}
