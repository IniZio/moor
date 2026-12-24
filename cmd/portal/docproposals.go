package main

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// The proposals a task's agent makes of the documents it changes through its propose tool all go through proposeOver:
// the key of the ask is over the version of the document the change is over, and the change passes checkedChange.

// ProposeRepoSpec keeps the task's proposed repository spec as an ask over its newest version, once the spec passes the
// checks a save makes and holds no hidden character on an added line. Its key holds that version. A task a Try measures
// keeps the proposal apart, over the version the task started under.
func (a asks) ProposeRepoSpec(ctx context.Context, id domain.TaskID, token string, in domain.Ask) (domain.Ask, error) {
	t, err := a.proposingTask(ctx, id, token)
	if err != nil {
		return domain.Ask{}, err
	}
	if a.repoSpecs == nil {
		return domain.Ask{}, fmt.Errorf("%w: this portal keeps no repository specs", domain.ErrRefused)
	}
	cur, err := a.repoSpecBase(ctx, t)
	if err != nil {
		return domain.Ask{}, err
	}
	return a.proposeOver(ctx, t, cur.N, in, func() (*domain.SpecChange, error) {
		return checkedChange(ctx, "", cur, in, a.checkedRepoSpec)
	})
}

// proposeOver keeps in, a proposal of one document over its version n, as an ask on t once change gives the change that
// passes the document's checks. Its key is made over n, so the same call over a newer version is a new ask and a call
// repeated over n finds its ask again, ended or not. A task no person who decides started gets the ask expiry.
func (a asks) proposeOver(ctx context.Context, t domain.Task, n int, in domain.Ask, change func() (*domain.SpecChange, error)) (domain.Ask, error) {
	in.Key = keyOver(in.Key, n)
	known, err := a.opening(ctx, t, &in, func(domain.Task) (domain.KeptProposal, error) {
		c, err := change()
		return domain.KeptProposal{Spec: c}, err
	})
	if err != nil || known != nil {
		return deref(known), err
	}
	c, err := change()
	if err != nil {
		return domain.Ask{}, err
	}
	in.Task = t.ID
	in.Spec, in.SpecEdits = c, nil
	return a.raise(ctx, a.expiring(t, in))
}

// repoSpecBase is the version of the repository's spec a proposal of t is over: the one a task a Try measures started
// under, else the newest.
func (a asks) repoSpecBase(ctx context.Context, t domain.Task) (domain.SettingsVersion, error) {
	if t.Measured() {
		return a.armRepoSpec(ctx, t)
	}
	return a.repoSpecs.Current(ctx, t.Repo) //nolint:wrapcheck // the service names the spec
}

// taskSpecBase is the version of the task's spec a proposal of t is over: for a task a Try measures the text it runs,
// which for a draft is the draft over the version it was made over, else the newest.
func (a asks) taskSpecBase(ctx context.Context, t domain.Task) (domain.StoredSpec, error) {
	switch {
	case t.Measured() && t.DraftOf != "":
		return a.draftSpec(ctx, t)
	case t.Measured():
		return a.armTaskSpec(ctx, t)
	}
	return a.taskSpecOf(ctx, t)
}

// takesProposalOf refuses t, with its spec cur, a proposal of that spec: a draft only when it ended, any other task as
// takesProposal does.
func (a asks) takesProposalOf(ctx context.Context, t domain.Task, cur domain.StoredSpec) error {
	if t.Measured() && t.DraftOf != "" {
		return a.keepsOpen(ctx, t)
	}
	return a.takesProposal(ctx, t, cur)
}
