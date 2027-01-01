package web

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
)

// Decider is the run page's decision on a proposal, for a surface outside the web: the same answer route, and the same
// reading of the change, that the page and the person tools use.
type Decider struct{ s *server }

// NewDecider is the decider over the portal's parts, as New takes them.
func NewDecider(cfg Config, deps Deps) *Decider { return &Decider{s: newServer(cfg, deps)} }

// Answer answers ask of the task as by, and types the answer to its agent, as the run page's answer route does.
func (d *Decider) Answer(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error) {
	return d.s.answer(ctx, id, ask, answer, by, sight)
}

// Deliver types the answer of a stored ask to its agent, as the run page's answer route does after it decided one.
func (d *Decider) Deliver(ctx context.Context, ask domain.Ask, by domain.Person) (domain.Ask, error) {
	return d.s.talk.DeliverInTurn(ctx, ask, by) //nolint:wrapcheck // the service names the ask and the task
}

// ProposalView is what the run page shows of an open spec proposal: its whole diff, what applying it reaches and how it
// moves the task's access, why Apply would refuse it, and the options beyond Apply and Drop. Read is false when the
// diff could not be read.
type ProposalView struct {
	Diff    []domain.DiffLine
	Lines   []string
	Refusal string
	Options []string
	Read    bool
}

// Proposal reads the open spec proposal c of t as the run page does, with the diff uncut.
func (d *Decider) Proposal(ctx context.Context, t domain.Task, c domain.SpecChange) ProposalView {
	var v askView
	var diff []domain.DiffLine
	var err error
	switch c.Kind() {
	case domain.SavedTaskKind, domain.TaskSpecKind:
		if d.s.deps.TaskSpecs == nil {
			return ProposalView{}
		}
		diff, err = d.s.deps.TaskSpecs.DiffFrom(ctx, c.File, c.Base, c.Text)
		d.s.fillTaskSpec(ctx, t, c, &v)
	case domain.BoxKind:
		if d.s.deps.TaskSpecs == nil {
			return ProposalView{}
		}
		diff, err = d.s.deps.TaskSpecs.DiffFrom(ctx, c.File, c.Base, c.Text)
		v.Access = d.s.boxAccess(ctx, t, c)
	case domain.RepoSpecKind:
		if d.s.deps.RepoSpecs == nil {
			return ProposalView{}
		}
		diff, err = d.s.deps.RepoSpecs.DiffFrom(ctx, c.Settings(t), c.Base, c.Text)
		v.Access = d.s.linkLines(ctx, c)
	case domain.SettingsKind:
		if d.s.deps.Settings == nil {
			return ProposalView{}
		}
		diff, err = d.s.deps.Settings.DiffFrom(ctx, c.Base, c.Text)
	}
	out := ProposalView{Diff: diff, Refusal: v.Refusal, Options: v.Options, Read: err == nil}
	if v.Reach != "" {
		out.Lines = append(out.Lines, v.Reach)
	}
	out.Lines = append(out.Lines, v.Access...)
	return out
}

// StaleLine is what the page says of an Apply that found the document moved on past the proposal's base.
func StaleLine(a domain.Ask) string { return staleLine(a) }
