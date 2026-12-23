package store

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// CopiesOfArm is what the arm run made in its copy of each repository, ordered by host then path, with the names of the
// branches the copy started with. A copy that was seeded and never written holds no branch and no pull request, and is
// left out.
func (s *Store) CopiesOfArm(ctx context.Context, armRun domain.TaskID) ([]domain.RepoMade, error) {
	rows, err := s.db.Query(ctx, "SELECT repo_host, repo_path, seeded, made FROM shadow_copies WHERE arm_run = $1 ORDER BY repo_host, repo_path", string(armRun))
	if err != nil {
		return nil, fmt.Errorf("the copies of arm run %s: %w", armRun, err)
	}
	all, err := pgx.CollectRows(rows, scanRepoMade)
	if err != nil {
		return nil, fmt.Errorf("the copies of arm run %s: %w", armRun, err)
	}
	var out []domain.RepoMade
	for _, r := range all {
		if !r.Made.Empty() {
			out = append(out, r)
		}
	}
	return out, nil
}

// scanRepoMade reads a row of shadow_copies as a repository with what the arm made in it and the branches its seed had.
func scanRepoMade(row pgx.CollectableRow) (domain.RepoMade, error) {
	var r domain.RepoMade
	var host, path string
	var seeded, doc []byte
	if err := row.Scan(&host, &path, &seeded, &doc); err != nil {
		return domain.RepoMade{}, fmt.Errorf("scan: %w", err)
	}
	r.Repo = domain.Repo{Host: domain.RepoHost(host), Path: domain.RepoPath(path)}
	if err := json.Unmarshal(doc, &r.Made); err != nil {
		return domain.RepoMade{}, fmt.Errorf("what the arm made in %s: %w", r.Repo, err)
	}
	if seeded != nil {
		var seed domain.CopySeed
		if err := json.Unmarshal(seeded, &seed); err != nil {
			return domain.RepoMade{}, fmt.Errorf("the seed of the copy of %s: %w", r.Repo, err)
		}
		r.Seeded = seed.Heads()
	}
	return r, nil
}

// KeptProposalsOfArm lists the proposals kept by every task of the arm run, the first its own task and the rest the
// tasks it started, the first kept first.
func (s *Store) KeptProposalsOfArm(ctx context.Context, armRun domain.TaskID) ([]domain.KeptProposal, error) {
	rows, err := s.db.Query(ctx, "SELECT "+keptColumns+" FROM kept_proposals WHERE task_id IN (SELECT id FROM tasks WHERE arm_run = $1) ORDER BY id", string(armRun))
	if err != nil {
		return nil, fmt.Errorf("proposals kept in arm run %s: %w", armRun, err)
	}
	out, err := pgx.CollectRows(rows, scanKept)
	if err != nil {
		return nil, fmt.Errorf("proposals kept in arm run %s: %w", armRun, err)
	}
	return out, nil
}

// ArmMade is everything the arm run made: what it wrote in its copies and the proposals its tasks kept.
func (s *Store) ArmMade(ctx context.Context, armRun domain.TaskID) (domain.ArmMade, error) {
	repos, err := s.CopiesOfArm(ctx, armRun)
	if err != nil {
		return domain.ArmMade{}, err
	}
	proposals, err := s.KeptProposalsOfArm(ctx, armRun)
	if err != nil {
		return domain.ArmMade{}, err
	}
	return domain.ArmMade{Repos: repos, Proposals: proposals}, nil
}
