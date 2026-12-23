package store

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// keptFile and keptSpec are the documents of a kept proposal's files and spec column.
type keptFile struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

type keptSpec struct {
	File string `json:"file,omitempty"`
	Base int    `json:"base"`
	Text string `json:"text"`
}

const keptColumns = "id, task_id, key, text, files, spec, created_at"

// KeepProposal keeps p once for its task and key, and gives the one kept, with whether this call kept it. A repeated
// call keeps nothing and gives the first proposal back.
func (s *Store) KeepProposal(ctx context.Context, p domain.KeptProposal) (domain.KeptProposal, bool, error) {
	files, spec, err := keptDocs(p)
	if err != nil {
		return domain.KeptProposal{}, false, fmt.Errorf("keep proposal %s of %s: %w", p.Key, p.Task, err)
	}
	tag, err := s.db.Exec(ctx, "INSERT INTO kept_proposals (task_id, key, text, files, spec) VALUES ($1, $2, $3, $4, $5) ON CONFLICT (task_id, key) DO NOTHING",
		string(p.Task), p.Key, p.Text, files, spec)
	if err != nil {
		return domain.KeptProposal{}, false, fmt.Errorf("keep proposal %s of %s: %w", p.Key, p.Task, err)
	}
	rows, err := s.db.Query(ctx, "SELECT "+keptColumns+" FROM kept_proposals WHERE task_id = $1 AND key = $2", string(p.Task), p.Key)
	if err != nil {
		return domain.KeptProposal{}, false, fmt.Errorf("read proposal %s of %s: %w", p.Key, p.Task, err)
	}
	got, err := pgx.CollectOneRow(rows, scanKept)
	if err != nil {
		return domain.KeptProposal{}, false, fmt.Errorf("read proposal %s of %s: %w", p.Key, p.Task, err)
	}
	return got, tag.RowsAffected() == 1, nil
}

// KeptProposals lists the proposals kept for the task, the first kept first.
func (s *Store) KeptProposals(ctx context.Context, id domain.TaskID) ([]domain.KeptProposal, error) {
	rows, err := s.db.Query(ctx, "SELECT "+keptColumns+" FROM kept_proposals WHERE task_id = $1 ORDER BY id", string(id))
	if err != nil {
		return nil, fmt.Errorf("proposals kept for %s: %w", id, err)
	}
	out, err := pgx.CollectRows(rows, scanKept)
	if err != nil {
		return nil, fmt.Errorf("proposals kept for %s: %w", id, err)
	}
	return out, nil
}

// keptDocs are the JSON of the files and of the spec, nil for the one the proposal does not have.
func keptDocs(p domain.KeptProposal) (files, spec []byte, err error) {
	if p.Files != nil {
		docs := make([]keptFile, len(p.Files))
		for i, f := range p.Files {
			docs[i] = keptFile{Path: f.Path, Text: f.Text}
		}
		if files, err = json.Marshal(docs); err != nil {
			return nil, nil, err //nolint:wrapcheck // the caller names the proposal
		}
	}
	if p.Spec != nil {
		spec, err = json.Marshal(keptSpec{File: p.Spec.File, Base: p.Spec.Base, Text: p.Spec.Text})
	}
	return files, spec, err //nolint:wrapcheck // the caller names the proposal
}

func scanKept(row pgx.CollectableRow) (domain.KeptProposal, error) {
	var p domain.KeptProposal
	var files, spec []byte
	if err := row.Scan(&p.ID, &p.Task, &p.Key, &p.Text, &files, &spec, &p.Created); err != nil {
		return domain.KeptProposal{}, fmt.Errorf("scan kept proposal: %w", err)
	}
	p.Created = p.Created.UTC()
	if files != nil {
		var docs []keptFile
		if err := json.Unmarshal(files, &docs); err != nil {
			return domain.KeptProposal{}, fmt.Errorf("the files of kept proposal %d: %w", p.ID, err)
		}
		p.Files = make([]domain.ProposedFile, len(docs))
		for i, d := range docs {
			p.Files[i] = domain.ProposedFile{Path: d.Path, Text: d.Text}
		}
	}
	if spec != nil {
		var doc keptSpec
		if err := json.Unmarshal(spec, &doc); err != nil {
			return domain.KeptProposal{}, fmt.Errorf("the spec of kept proposal %d: %w", p.ID, err)
		}
		p.Spec = &domain.SpecChange{File: doc.File, Base: doc.Base, Text: doc.Text}
	}
	return p, nil
}
