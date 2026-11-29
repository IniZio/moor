package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"

	"github.com/IniZio/moor/internal/adapter/githome"
	"github.com/IniZio/moor/internal/adapter/skillpack"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/web"
)

// skillsNotice is the entry the screens list a problem with the skills of the home under.
const skillsNotice = "team home skills"

// keptHomes is how many recent commits of the home a replica keeps the skills of. A task asks for the skills of
// the commit it started at, which the replica may have left behind by the time its desk asks.
const keptHomes = 4

// skillSet is the skills of the home at one commit. Exact is false when the commit asked for is no longer held, and
// Commit is the one the skills are of then.
type skillSet struct {
	Pack   skillpack.Pack
	Commit domain.Commit
	Exact  bool
}

var errHomeNotFetched = errors.New("the team home has not been fetched yet")

// skillSource is the team's home read for the skills of a task. An empty commit asks for the current ones.
type skillSource interface {
	SkillsAt(commit domain.Commit) (skillSet, error)
}

// homeSource is the team's home: its task specs and its skills.
type homeSource interface {
	web.SpecSource
	skillSource
}

// skillsProblem is the entry that tells why skills are left out, or none when all are placed.
func skillsProblem(p skillpack.Pack) []domain.SpecFile {
	if p.Problem == "" {
		return nil
	}
	return []domain.SpecFile{{File: skillsNotice, Problem: p.Problem}}
}

type heldSkills struct {
	commit domain.Commit
	pack   skillpack.Pack
}

// remember keeps the skills of a fetched commit and drops the oldest beyond keptHomes. A commit fetched again takes
// the new skills, whose pins may have been fetched or allowed since. The caller holds h.mu.
func (h *homeRepo) remember(snap githome.Snapshot) {
	c := domain.Commit(snap.Commit)
	for i, k := range h.kept {
		if k.commit == c {
			h.kept[i].pack = snap.Skills
			return
		}
	}
	h.kept = append([]heldSkills{{c, snap.Skills}}, h.kept...)
	if len(h.kept) > keptHomes {
		h.kept = h.kept[:keptHomes]
	}
}

// SkillsAt gives the skills of the commit when the replica still holds it, and else those of its newest copy.
func (h *homeRepo) SkillsAt(commit domain.Commit) (skillSet, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.kept) == 0 {
		return skillSet{}, errHomeNotFetched
	}
	for _, k := range h.kept {
		if commit == "" || k.commit == commit {
			return skillSet{Pack: k.pack, Commit: k.commit, Exact: true}, nil
		}
	}
	return skillSet{Pack: h.kept[0].pack, Commit: h.kept[0].commit}, nil
}

// folderHome is a team home that is a folder, which is read on every call.
type folderHome struct{ files fs.FS }

func (h folderHome) TaskSpecs(ctx context.Context) ([]domain.SpecFile, error) {
	out, err := yamlfile.NewHome(h.files).TaskSpecs(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the one caller of the home wraps it
	}
	return append(out, skillsProblem(h.skills())...), nil
}

func (h folderHome) SkillsAt(domain.Commit) (skillSet, error) {
	return skillSet{Pack: h.skills(), Exact: true}, nil
}

// skills of a folder home leave out what its lock pins, and say so, since a folder has no App to fetch them with.
func (h folderHome) skills() skillpack.Pack {
	p := skillpack.ReadFS(h.files)
	if _, err := fs.Stat(h.files, skillpack.LockFile); err != nil {
		return p
	}
	return p.With(skillpack.Pack{Problem: "The pinned skills are not placed: " + skillpack.LockFile + " is read only from a home that PORTAL_HOME_REPO names."})
}

// SkillsAt of no home is no skills.
func (noSpecs) SkillsAt(domain.Commit) (skillSet, error) { return skillSet{Exact: true}, nil }

// skills serves the desk of a task the skills of the home as they were when the task started.
type skills struct {
	tokens tokens
	db     *store.Store
	tasks  *task.Service
	home   skillSource
	log    *slog.Logger
}

func newSkills(cfg config, db *store.Store, tasks *task.Service, home skillSource) skills {
	return skills{tokens: newTokens(cfg.secretKey), db: db, tasks: tasks, home: home, log: slog.Default()}
}

// Skills is the archive of the task's skills and its repository's own, empty when the home has none. A task whose commit the replica no
// longer holds gets the replica's newest skills, and the task says so in a note.
func (s skills) Skills(ctx context.Context, id domain.TaskID, token string) ([]byte, error) {
	if !s.tokens.verifyTask(id, token) {
		return nil, domain.ErrBadToken
	}
	t, err := s.db.Load(ctx, id)
	if err != nil {
		return nil, err //nolint:wrapcheck // the web branches on domain.ErrNotFound
	}
	set, err := s.home.SkillsAt(t.HomeCommit)
	if err != nil {
		s.record(ctx, t, domain.NoteText(domain.PhaseSkillsPlaced, "none, "+err.Error()))
		return nil, fmt.Errorf("skills of task %s: %w", id, err)
	}
	if !set.Exact {
		s.note(ctx, t, set.Commit)
	}
	archive, err := set.Pack.ArchiveFor(string(t.Repo.Host), string(t.Repo.Path))
	if err != nil {
		s.record(ctx, t, domain.NoteText(domain.PhaseSkillsPlaced, "none, the skills could not be archived: "+err.Error()))
		return nil, fmt.Errorf("archive the skills of task %s: %w", id, err)
	}
	s.record(ctx, t, placedText(set, set.Pack.PlacedFor(string(t.Repo.Host), string(t.Repo.Path))))
	return archive, nil
}

// placedText tells what the desk got: the team skills and the home commit they are of, or why there are none, then the
// repository's own skills and any team skill they replace, then what the home holds that was left out.
func placedText(set skillSet, placed skillpack.Placement) string {
	head := "none"
	switch {
	case len(placed.Team) > 0:
		head = strings.Join(placed.Team, ", ")
	case len(placed.Repository) > 0:
		head = "no team skills"
	case set.Pack.Problem == "":
		head = "none, the home has none"
	}
	if set.Commit != "" {
		head += " at " + set.Commit.Short()
	}
	if len(placed.Repository) > 0 {
		head += "\nRepository skills: " + strings.Join(placed.Repository, ", ")
	}
	switch len(placed.Replaced) {
	case 0:
	case 1:
		head += "\nThe repository's own skill " + placed.Replaced[0] + " is placed in place of the team skill of that name."
	default:
		head += "\nThe repository's own skills " + strings.Join(placed.Replaced, ", ") + " are placed in place of the team skills of those names."
	}
	if set.Pack.Problem != "" {
		head += "\n" + set.Pack.Problem
	}
	return domain.NoteText(domain.PhaseSkillsPlaced, head)
}

// setupLines gives the setup line of a task's repository from the home as it was when the task started, as the skills
// are given. A home not fetched yet is an error, so the start waits instead of skipping a line the repository has.
func setupLines(home skillSource) func(context.Context, domain.Task) (string, error) {
	return func(_ context.Context, t domain.Task) (string, error) {
		set, err := home.SkillsAt(t.HomeCommit)
		if err != nil {
			return "", fmt.Errorf("setup line of task %s: %w", t.ID, err)
		}
		return set.Pack.SetupFor(string(t.Repo.Host), string(t.Repo.Path)), nil
	}
}

func (s skills) note(ctx context.Context, t domain.Task, got domain.Commit) {
	s.record(ctx, t, domain.NoteText(domain.PhaseSkills, "the home commit "+t.HomeCommit.Short()+" is no longer held, so the skills are those of "+got.Short()))
}

// record writes a note on the task, once whatever the number of fetches. A task that has ended takes none.
func (s skills) record(ctx context.Context, t domain.Task, text string) {
	_, err := s.tasks.Report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: text})
	if err != nil && !errors.Is(err, domain.ErrRefused) {
		s.log.Warn("skills note not recorded", "task", t.ID, "err", err)
	}
}
