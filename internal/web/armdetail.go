package web

import (
	"context"
	"log/slog"

	"github.com/IniZio/moor/internal/domain"
)

// armDetailView is the Try tab of a task a Try measured: the arm the task ran in, as three panels.
type armDetailView struct {
	Tasks     armTasksView
	Made      armMadeView
	Proposals armProposalsView
}

// armDetailOf reads the arm of t, whichever task of it t is, and builds its three panels. It is nil when no Try measured
// t, or when no Try is served.
func (s *server) armDetailOf(ctx context.Context, t domain.Task) (*armDetailView, error) {
	if !t.Measured() || s.deps.HomeTries == nil {
		return nil, nil
	}
	tries := s.deps.HomeTries
	tasks, err := tries.TasksOfArm(ctx, t.ArmRun)
	if err != nil {
		return nil, wrapRead("tasks of the arm", t.ArmRun, err)
	}
	tree := domain.ArmTree(tasks)
	ids := make([]domain.TaskID, len(tree))
	for i, a := range tree {
		ids[i] = a.ID
	}
	usage, err := tries.Usages(ctx, ids)
	if err != nil {
		return nil, wrapRead("usage of the arm", t.ArmRun, err)
	}
	made, err := tries.ArmMade(ctx, t.ArmRun)
	if err != nil {
		return nil, wrapRead("what the arm made", t.ArmRun, err)
	}
	of, known, err := tries.TryOfArm(ctx, t.ArmRun)
	if err != nil {
		return nil, wrapRead("the Try of the arm", t.ArmRun, err)
	}
	sees := sightOf(ctx).Sees
	home, seenHome := "", false
	if h, ok := s.deps.Home.(HomePage); ok {
		home, _ = h.HomePage()
		seenHome = sees(domain.Repo{Host: domain.DefaultRepoHost, Path: domain.RepoPath(home)})
	}
	saved := savedTaskNames(tasks)
	return &armDetailView{
		Tasks:     armTasksOf(of, known, tree, usage),
		Made:      armMadeOf(t.ID, made, sees),
		Proposals: armProposalsOf(made.Proposals, home, seenHome, saved),
	}, nil
}

// savedTaskNames names the saved task of a file the way the tasks of the arm do, and gives its address. A proposal of a
// task's saved task is over the file that task runs from, so the arm holds its name. A file no task of the arm runs from
// is named by its slug.
func savedTaskNames(tasks []domain.Task) func(file string) (name, href string) {
	names := make(map[string]string, len(tasks))
	for _, t := range tasks {
		if t.Spec != nil {
			names[t.Spec.File] = string(t.Spec.Name)
		}
	}
	return func(file string) (string, string) {
		if name, ok := names[file]; ok {
			return name, savedTaskHref(file)
		}
		return savedSlug(file), savedTaskHref(file)
	}
}

// armDetail reads the arm of t for the page. A read that fails leaves the page without its Try tab, and says why in the log.
func (s *server) armDetail(ctx context.Context, t domain.Task) *armDetailView {
	v, err := s.armDetailOf(ctx, t)
	if err != nil {
		slog.WarnContext(ctx, "read the arm of the task", "task", t.ID, "err", err)
	}
	return v
}
