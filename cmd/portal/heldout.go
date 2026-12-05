package main

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/IniZio/moor/internal/adapter/githome"
	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/settings"
)

// heldOutBy starts the held-out Tries.
var heldOutBy = domain.ServicePerson("held-out")

// heldOut tries each move of the team home on the held-out set, the new home against the one before, and on a loss
// pushes the revert to a branch and asks the task whose proposal the move merged to merge it. Nothing waits on it.
type heldOut struct {
	db        *store.Store
	home      *homeRepo
	hub       *githubApp
	tries     *inbound.Service
	asks      asks
	settings  func(context.Context) (domain.HeldOut, error)
	publicURL string
	log       *slog.Logger
}

// newHeldOut is the held-out runner of a home fetched from a repository, which it hears move, and nil for any other.
func newHeldOut(specs homeSource, hub *githubApp, events *inbound.Service, taskAsks asks, svc *settings.Service, publicURL string) *heldOut {
	home, ok := specs.(*homeRepo)
	if !ok {
		return nil
	}
	h := &heldOut{db: taskAsks.db, home: home, hub: hub, tries: events, asks: taskAsks, settings: svc.HeldOut, publicURL: publicURL, log: slog.Default()}
	home.onMove(h.moved)
	return h
}

// moved starts the held-out Tries when this replica is the one the store tells the home moved.
func (h *heldOut) moved(ctx context.Context, snap githome.Snapshot) {
	to := domain.Commit(snap.Commit)
	from, moved, err := h.db.MoveHomeHead(ctx, h.home.repo, to)
	if err != nil || !moved {
		h.warn("home head not moved", err)
		return
	}
	born, err := h.bornFrom(ctx, snap.Message)
	if err != nil {
		h.warn("held-out cases not read", err)
		return
	}
	cases, err := h.cases(ctx, born.repo)
	if err != nil {
		h.warn("held-out cases not read", err)
		return
	}
	run := domain.HeldOutRun{From: from, To: to, Task: born.task, Pull: born.pull}
	specs, inputs := domain.HeldOutPlan(cases)
	for _, spec := range specs {
		id, err := h.tries.StartTry(ctx, domain.TryStart{Spec: spec, Cases: inputs[spec], Change: domain.HomeRefs{Ref: string(to), BaseRef: string(from)}, N: 1}, heldOutBy, domain.Sight{})
		if id != 0 {
			run.Tries = append(run.Tries, id)
		}
		h.warn("held-out try of "+spec+" not started whole", err)
	}
	if len(run.Tries) > 0 {
		h.warn("held-out run not kept", h.db.AddHeldOut(ctx, run))
	}
	h.log.Info("home moved, held-out set started", "from", from.Short(), "to", to.Short(), "tries", len(run.Tries))
}

// cases are the settings' fixture cases and the newest real runs of each spec on repositories other than the one
// the change came from.
func (h *heldOut) cases(ctx context.Context, skip domain.Repo) ([]domain.HeldOutCase, error) {
	set, err := h.settings(ctx)
	if err != nil || set.RecentRuns() == 0 {
		return set.Cases, err
	}
	files, err := h.home.TaskSpecs(ctx)
	out := set.Cases
	for _, f := range files {
		var runs []domain.Task
		if f.Valid() && err == nil {
			runs, err = h.db.RecentRuns(ctx, string(f.Spec.Name), set.RecentRuns(), skip)
		}
		for _, t := range runs {
			out = append(out, domain.HeldOutCase{Spec: string(f.Spec.Name), Input: domain.RunInput(t)})
		}
	}
	if err != nil {
		return nil, fmt.Errorf("the specs' recent runs: %w", err)
	}
	return out, nil
}

// born is where a home commit's change came from: the pull request it merged, and the task that proposed it with
// that task's repository. All are empty when the commit names no pull request or no task proposed it.
type born struct {
	pull int
	task domain.TaskID
	repo domain.Repo
}

func (h *heldOut) bornFrom(ctx context.Context, message string) (born, error) {
	n, ok := domain.MergedPull(message)
	if !ok {
		return born{}, nil
	}
	id, repo, err := h.db.ProposedFrom(ctx, h.home.repo, n)
	if err != nil {
		return born{}, fmt.Errorf("where the change came from: %w", err)
	}
	return born{pull: n, task: id, repo: repo}, nil
}

// loop judges the held-out runs every interval until ctx ends.
func (h *heldOut) loop(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			h.judge(ctx)
		}
	}
}

// judge gives each held-out run whose tasks all ended its verdict, and asks for the revert of a loss once. A revert
// that fails is logged and not tried again. The run keeps the revert's branch as its change.
func (h *heldOut) judge(ctx context.Context) {
	runs, err := h.db.PendingHeldOuts(ctx)
	h.warn("held-out runs not read", err)
	for _, run := range runs {
		rows, err := h.rows(ctx, run)
		if err != nil {
			h.warn("held-out run not read", err)
			continue
		}
		v := domain.JudgeHeldOut(rows)
		if !v.Ended {
			continue
		}
		if ok, err := h.db.SetHeldOut(ctx, run.To, "", v.Name(), ""); err != nil || !ok || !v.Lost {
			h.warn("held-out verdict not kept", err)
			continue
		}
		branch, err := h.revert(ctx, run, v)
		if err != nil {
			h.warn("revert of a held-out loss not asked", err)
			continue
		}
		_, err = h.db.SetHeldOut(ctx, run.To, domain.HeldOutLost, domain.HeldOutLost, branch)
		h.warn("revert branch not kept", err)
	}
}

// rows are the run's tasks, each with its verdict and whether it ended, the case named with its spec.
func (h *heldOut) rows(ctx context.Context, run domain.HeldOutRun) ([]domain.TryRow, error) {
	var rows []domain.TryRow
	for _, id := range run.Tries {
		try, err := h.db.LoadTry(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("try %d: %w", id, err)
		}
		for _, tt := range try.Tasks {
			tt.Case = try.Spec + " on " + tt.Case
			row, err := h.row(ctx, tt)
			if err != nil {
				return nil, err
			}
			rows = append(rows, row)
		}
	}
	return rows, nil
}

func (h *heldOut) row(ctx context.Context, tt domain.TryTask) (domain.TryRow, error) {
	t, err := h.db.Load(ctx, tt.Task)
	if err != nil {
		return domain.TryRow{}, fmt.Errorf("task %s: %w", tt.Task, err)
	}
	versions, err := h.db.Versions(ctx, t.ID)
	if err != nil {
		return domain.TryRow{}, fmt.Errorf("results of %s: %w", t.ID, err)
	}
	row := domain.TryRow{TryTask: tt, Verdict: domain.Verdict(t.State, domain.StandingLine(versions)), Minutes: -1}
	if !t.EndedAt.IsZero() {
		row.Minutes = t.EndedAt.Sub(t.CreatedAt).Minutes()
	}
	return row, nil
}

// revert pushes a branch of the home that puts each file the move changed back as it was before it, and asks the
// task that proposed the move to merge it. A move no task proposed has no one to ask; its branch stays.
func (h *heldOut) revert(ctx context.Context, run domain.HeldOutRun, v domain.HeldOutVerdict) (string, error) {
	a, err := h.hub.adapter(ctx)
	if err != nil {
		return "", err
	}
	token, err := h.home.token(ctx, h.home.repo)
	if err != nil {
		return "", err
	}
	files, err := githome.Revert(ctx, githome.Remote{URL: h.home.url(h.home.repo), Token: token}, string(run.From), string(run.To))
	if err != nil {
		return "", fmt.Errorf("revert: %w", err)
	}
	repo := string(h.home.repo.Path)
	change := github.Change{Branch: "moor/held-out-revert-" + run.To.Short(), Base: h.home.followed(), Title: "Revert home " + run.To.Short() + ": it lost on the held-out set"}
	for _, f := range files {
		change.Files = append(change.Files, github.ChangeFile{Path: f.Path, Text: f.Text, BaseBlob: f.BaseBlob, Gone: f.Gone})
	}
	if err := a.PushChange(ctx, repo, change); err != nil {
		return "", fmt.Errorf("push the revert to %s: %w", repo, err)
	}
	if run.Task == "" {
		h.log.Warn("held-out loss of a home change no task proposed: its revert waits on a branch", "branch", change.Branch)
		return change.Branch, nil
	}
	text := fmt.Sprintf("Held-out lost: revert %s?\n\nHome %s passed %d of %d held-out cases, home %s passed %d. Revert merges %s, which puts back what %s changed.\n\nCompare:",
		run.To.Short(), run.To.Short(), v.Cand, v.Judged, run.From.Short(), v.Base, change.Branch, run.To.Short())
	for _, id := range run.Tries {
		text += " " + h.publicURL + "/tries/" + strconv.FormatInt(int64(id), 10)
	}
	ask := domain.Ask{
		Task: run.Task, Key: "held-out-revert-" + string(run.To), Kind: domain.AskPropose, Text: text,
		Options: []string{domain.RevertAnswer, domain.KeepAnswer}, Branch: change.Branch,
	}
	if _, err := h.asks.raise(ctx, ask); err != nil {
		return "", fmt.Errorf("ask %s to revert: %w", run.Task, err)
	}
	return change.Branch, nil
}

func (h *heldOut) warn(msg string, err error) {
	if err != nil {
		h.log.Warn(msg, "err", err)
	}
}
