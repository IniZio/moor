package main

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
)

// reachOf is what applying c lets t reach that it does not reach under the version it holds, as the agent that asked is
// told once a person applies it, and the grants t holds after it: nothing for an ended task, whose Apply moves no
// access. A failure to read the change is in Unread, never left out.
func (a asks) reachOf(ctx context.Context, t domain.Task, c domain.SpecChange) (domain.AppliedReach, []domain.TaskRepo) {
	if !t.State.Live() {
		return domain.AppliedReach{}, nil
	}
	spec, err := a.taskSpecs.Own(c.Text)
	if err != nil {
		return domain.AppliedReach{Unread: err.Error()}, nil
	}
	next, changes, err := t.AccessChange(spec.Forge)
	if err != nil {
		return domain.AppliedReach{Unread: err.Error()}, nil
	}
	was, err := grantedHosts(ctx, a.db, t)
	if err != nil {
		return domain.AppliedReach{Unread: err.Error()}, next
	}
	r := domain.AppliedReach{Grants: domain.GrantLines(changes), Since: t.SpecVersion}
	r.Added, r.Held, r.Removed = domain.HostReach(was, spec.Hosts)
	only, err := a.taskSpecs.PermissionsOnly(ctx, c.File, c.Base, c.Text)
	if err != nil {
		r.Unread = err.Error()
	}
	r.Later = !only
	return r, next
}
