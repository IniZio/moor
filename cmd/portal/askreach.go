package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/proxy"
)

// reachBound is how long an Apply waits on GitHub for what the run reaches, as making a task waits for its read set.
// Past it the version still saves, and the agent is told what the run reaches could not be read.
const reachBound = makingBound

// reaching gives a the policies a task's Box proxy reads, so an Apply tells the agent what its run reaches.
func (a asks) reaching(p proxyAPI) asks {
	a.policy = p.hostPolicy
	return a
}

// hostPolicy is the policy t's Box proxy reads at its next poll, as Policy builds it, and t's blocked requests. It
// leaves out what only GitHub's own requests are judged by, and notes nothing on the task.
func (a proxyAPI) hostPolicy(ctx context.Context, t domain.Task) (domain.Policy, []domain.BlockedRequest, error) {
	p, _, err := taskPolicy(ctx, a.svc, a.reads, domain.BoxProxy, a.portal, t)
	if err != nil {
		return domain.Policy{}, nil, err
	}
	if p, _, err = a.specs.Merge(ctx, p, t.SettingsRepo()); err != nil {
		return domain.Policy{}, nil, err //nolint:wrapcheck // the service names the repository
	}
	p, blocked, err := a.withTaskHosts(ctx, p, t)
	return p.WithPreset(), blocked, err
}

// reachOf is what applying c lets t reach, as the agent that asked is told once a person applies it, and the grants t
// holds after it: nothing for an ended task, whose Apply moves no access. The hosts are judged by the policy t's proxy
// reads before the Apply and the one it reads after, so call the result once the version is saved. A failure to read
// the change is in Unread, never left out.
func (a asks) reachOf(ctx context.Context, t domain.Task, c domain.SpecChange) (func(context.Context) domain.AppliedReach, []domain.TaskRepo) {
	said := func(r domain.AppliedReach) func(context.Context) domain.AppliedReach {
		return func(context.Context) domain.AppliedReach { return r }
	}
	if !t.State.Live() {
		return said(domain.AppliedReach{}), nil
	}
	spec, err := a.taskSpecs.Own(c.Text)
	if err != nil {
		return said(domain.AppliedReach{Unread: err.Error()}), nil
	}
	next, changes, err := t.AccessChange(spec.Forge)
	if err != nil {
		return said(domain.AppliedReach{Unread: err.Error()}), nil
	}
	r := domain.AppliedReach{Grants: domain.GrantLines(changes)}
	only, err := a.taskSpecs.PermissionsOnly(ctx, c.File, c.Base, c.Text)
	if err != nil {
		why := fmt.Sprintf("moor could not read version %d of %s", c.Base, c.File)
		return said(domain.AppliedReach{Unread: conversation.RenderWords(ctx, err, why, "reach of a proposal not read", "task", t.ID)}), next
	}
	r.Later = !only
	base, err := taskSpecOf(a.db)(ctx, t)
	if err == nil {
		r.Already, err = alreadyHeld(t, base.Forge, spec.Forge, changes)
	}
	by := time.Now().Add(a.limits.reaching())
	var before domain.Policy
	if err == nil {
		before, err = a.policyBy(ctx, by, t)
	}
	if err != nil {
		return said(domain.AppliedReach{Unread: conversation.RenderWords(ctx, err, "moor could not read what this run reaches now", "reach of a proposal not read", "task", t.ID)}), next
	}
	return func(ctx context.Context) domain.AppliedReach {
		ctx, cancel := context.WithDeadline(ctx, by)
		defer cancel()
		return a.hostsAfter(ctx, t, before, base.Hosts, spec.Hosts, r)
	}, next
}

// policyBy is the policy t's Box proxy reads, read from GitHub no later than by.
func (a asks) policyBy(ctx context.Context, by time.Time, t domain.Task) (domain.Policy, error) {
	ctx, cancel := context.WithDeadline(ctx, by)
	defer cancel()
	p, _, err := a.policy(ctx, t)
	return p, err
}

// hostsAfter is r with what t reaches on each host the hosts lines was and now name, judged by the policy before the
// Apply and the one t's proxy reads now that it is saved.
func (a asks) hostsAfter(ctx context.Context, t domain.Task, before domain.Policy, was, now []domain.HostAllow, r domain.AppliedReach) domain.AppliedReach {
	moved, err := a.db.Load(ctx, t.ID)
	if err != nil {
		return domain.AppliedReach{Unread: conversation.Words(ctx, err, "moor could not read the task again", "reach after an Apply not read", "task", t.ID)}
	}
	after, refused, err := a.policy(ctx, moved)
	if err != nil {
		return domain.AppliedReach{Unread: conversation.Words(ctx, err, "moor could not read what this run reaches after the Apply", "reach after an Apply not read", "task", t.ID)}
	}
	judge := func(applied bool, h domain.HostPort, m domain.Method, path string) bool {
		pol := before
		if applied {
			pol = after
		}
		return proxy.Passes(pol, strings.Replace(string(h.Host), "*", "x", 1), h.Port, m, path)
	}
	r.Hosts = domain.ReachOf(was, now, refused, t.Repo, judge)
	return r
}

// alreadyHeld are the grants the text grants that the base text did not, which t holds already, so changes, how its
// grants move, leaves them out.
func alreadyHeld(t domain.Task, base, text []domain.ForgeGrant, changes []domain.GrantChange) ([]string, error) {
	was, err := domain.ResolveGrants(base, t.Repo)
	if err != nil {
		return nil, err //nolint:wrapcheck // the grants name what does not resolve
	}
	_, added, err := domain.Task{Repo: t.Repo, Repos: was}.AccessChange(text)
	var out []string
	for _, c := range added {
		if slices.ContainsFunc(changes, func(m domain.GrantChange) bool { return m.Repo == c.Repo }) {
			continue
		}
		for _, l := range domain.GrantLines([]domain.GrantChange{{Repo: c.Repo, Added: c.Added, AddedPaths: c.AddedPaths, AddedPushes: c.AddedPushes}}) {
			out = append(out, strings.TrimPrefix(l, "Adds "))
		}
	}
	return out, err //nolint:wrapcheck // the grants name what does not resolve
}
