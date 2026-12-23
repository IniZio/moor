package main

import (
	"context"
	"fmt"
	"slices"

	"github.com/IniZio/moor/internal/domain"
)

// SaveShadow keeps what a measured task made on the shadow forge its Box egress proxy serves. Each save replaces the
// last, so any replica, and a restarted one, shows the newest, and none with less than the last is kept.
func (a proxyAPI) SaveShadow(ctx context.Context, id domain.TaskID, token string, sv domain.ShadowSaved) error {
	if err := a.shadowProxy(ctx, id, token); err != nil {
		return err
	}
	return a.db.SaveShadow(ctx, id, sv) //nolint:wrapcheck // the store names the task
}

// ShadowSaved is what the task's Box egress proxy last saved of its shadow forge, with its bundle.
func (a proxyAPI) ShadowSaved(ctx context.Context, id domain.TaskID, token string) (domain.ShadowSaved, error) {
	if err := a.shadowProxy(ctx, id, token); err != nil {
		return domain.ShadowSaved{}, err
	}
	return a.db.ShadowSaved(ctx, id) //nolint:wrapcheck // the store names the task
}

// shadowProxy refuses a token that is not the Box egress proxy's of a task a Try measures.
func (a proxyAPI) shadowProxy(ctx context.Context, id domain.TaskID, token string) error {
	_, err := a.shadowTask(ctx, id, token)
	return err
}

// shadowTask is shadowProxy that gives the task too.
func (a proxyAPI) shadowTask(ctx context.Context, id domain.TaskID, token string) (domain.Task, error) {
	kind, t, err := a.kind(ctx, id, token)
	if err != nil {
		return domain.Task{}, err
	}
	if kind != domain.BoxProxy || !t.Measured() {
		return domain.Task{}, fmt.Errorf("the %s proxy of task %s has no shadow forge: %w", kind, id, domain.ErrBadToken)
	}
	return t, nil
}

// copyOf is the arm run of the task whose Box egress proxy holds token, and the task's copy of repo, after checking that
// repo is in the task's copies, in any case: its own repository or one its row names, on GitHub.
func (a proxyAPI) copyOf(ctx context.Context, id domain.TaskID, token string, repo domain.Repo) (domain.TaskID, domain.Copy, error) {
	t, err := a.shadowTask(ctx, id, token)
	if err != nil {
		return "", domain.Copy{}, err
	}
	if t.ArmRun == "" {
		return "", domain.Copy{}, fmt.Errorf("task %s has no arm run: %w", id, domain.ErrBadToken)
	}
	copies := t.Copies()
	i := slices.IndexFunc(copies, func(c domain.Copy) bool { return c.Repo.Key() == repo.Key() })
	if i < 0 {
		return "", domain.Copy{}, fmt.Errorf("task %s has no copy of %s: %w", id, repo, domain.ErrNotFound)
	}
	return t.ArmRun, copies[i], nil
}

// LoadCopy is the copy of repo that the arm of the task holds, when its version is above after.
func (a proxyAPI) LoadCopy(ctx context.Context, id domain.TaskID, token string, repo domain.Repo, after int64) (domain.CopySaved, bool, error) {
	arm, _, err := a.copyOf(ctx, id, token, repo)
	if err != nil {
		return domain.CopySaved{}, false, err
	}
	return a.db.LoadCopy(ctx, arm, repo, after) //nolint:wrapcheck // the store names the copy
}

// SaveCopy stores the task's copy of repo as the version after read, as the store says.
func (a proxyAPI) SaveCopy(ctx context.Context, id domain.TaskID, token string, repo domain.Repo, read int64, c domain.CopySaved) (int64, error) {
	arm, _, err := a.copyOf(ctx, id, token, repo)
	if err != nil {
		return 0, err
	}
	return a.db.SaveCopy(ctx, arm, repo, read, c) //nolint:wrapcheck // the store names the copy
}

// CopyOpened is the report of the task's Box egress proxy that it opened its copy of repo.
func (a proxyAPI) CopyOpened(ctx context.Context, id domain.TaskID, token string, repo domain.Repo, o domain.CopyOpened) error {
	_, c, err := a.copyOf(ctx, id, token, repo)
	if err != nil {
		return err
	}
	_, err = a.tasks.RecordNote(ctx, id, o.Note(c.Repo))
	return err //nolint:wrapcheck // the web branches on the service's own errors
}

// CopyMade is what the arm run made in its copy of repo, nothing when it saved none.
func (a proxyAPI) CopyMade(ctx context.Context, arm domain.TaskID, repo domain.Repo) (domain.ShadowMade, error) {
	c, _, err := a.db.LoadCopy(ctx, arm, repo, 0)
	return c.Made, err //nolint:wrapcheck // the store names the copy
}

// ShadowMade is what the task made on its shadow forge, as its proxy last saved it.
func (a proxyAPI) ShadowMade(ctx context.Context, id domain.TaskID) (domain.ShadowMade, error) {
	return a.db.ShadowMade(ctx, id) //nolint:wrapcheck // the store names the task
}
