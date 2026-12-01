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
	"github.com/IniZio/moor/internal/machine"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/web"
)

// skillsNotice is the entry the screens list a problem with the skills of the home under.
const skillsNotice = "team home skills"

// keptHomes is how many recent commits of the home a replica keeps the skills of. A task asks for the skills of
// the commit it started at, which the replica may have left behind by the time its desk asks.
const keptHomes = 4

// skillSet is the skills of the home at one commit, and the pins its lock file names, as name repo@commit.
type skillSet struct {
	Pack   skillpack.Pack
	Commit domain.Commit
	Pins   []string
}

var errHomeNotFetched = errors.New("the team home has not been fetched yet")

// skillSource is the team's home read for the skills of a task. An empty commit asks for the current ones, and any
// other gets that exact commit or an error. Unplaced gives why pinned skills of the commit are left out, judged when
// asked, or "" when none is.
type skillSource interface {
	SkillsAt(ctx context.Context, commit domain.Commit) (skillSet, error)
	Unplaced(ctx context.Context, commit domain.Commit) (string, error)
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

// heldSkills is a fetched commit of the home, as fetched, and its skills with the pins as last judged.
type heldSkills struct {
	commit domain.Commit
	home   githome.Snapshot
	pack   skillpack.Pack
}

// remember keeps the skills of a fetched commit and drops the oldest beyond keptHomes. A commit fetched again takes
// the new skills, whose pins may have been fetched or allowed since. The caller holds h.mu.
func (h *homeRepo) remember(home githome.Snapshot, pack skillpack.Pack) {
	c := domain.Commit(home.Commit)
	for i, k := range h.kept {
		if k.commit == c {
			h.kept[i].home, h.kept[i].pack = home, pack
			return
		}
	}
	h.kept = append([]heldSkills{{c, home, pack}}, h.kept...)
	if len(h.kept) > keptHomes {
		h.kept = h.kept[:keptHomes]
	}
}

// keep sets the skills of a held commit, and of the copy the screens show when it is that commit. The caller holds h.mu.
func (h *homeRepo) keep(commit domain.Commit, pack skillpack.Pack) {
	for i := range h.kept {
		if h.kept[i].commit == commit {
			h.kept[i].pack = pack
		}
	}
	if h.snap != nil && domain.Commit(h.snap.Commit) == commit {
		snap := *h.snap
		snap.Skills = pack
		h.snap = &snap
	}
}

// keepBehind keeps a commit fetched for a task behind the newest, which stays the one a task with no commit gets.
// The caller holds h.mu.
func (h *homeRepo) keepBehind(home githome.Snapshot, pack skillpack.Pack) {
	h.remember(home, pack)
	if h.snap != nil && len(h.kept) > 1 && h.kept[0].commit != domain.Commit(h.snap.Commit) {
		h.kept[0], h.kept[1] = h.kept[1], h.kept[0]
	}
}

// at is the held commit asked for, the newest for none, or else that exact commit fetched by its hash. A commit the
// home no longer reaches is an *unreachableHome, never another commit's skills.
func (h *homeRepo) at(ctx context.Context, commit domain.Commit) (heldSkills, error) {
	h.mu.Lock()
	n := len(h.kept)
	for _, k := range h.kept {
		if commit == "" || k.commit == commit {
			h.mu.Unlock()
			return k, nil
		}
	}
	h.mu.Unlock()
	if n == 0 {
		return heldSkills{}, errHomeNotFetched
	}
	snap, err := h.snapshot(ctx, githome.Remote{Commit: string(commit)})
	if err != nil {
		return heldSkills{}, &unreachableHome{commit: commit, err: err}
	}
	return h.hold(ctx, snap), nil
}

// snapshot fetches the home at what r names, with this replica's address and token.
func (h *homeRepo) snapshot(ctx context.Context, r githome.Remote) (githome.Snapshot, error) {
	token, err := h.token(ctx, h.repo)
	if err != nil {
		return githome.Snapshot{}, err
	}
	fetchCtx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	r.URL, r.Token = h.url(h.repo), token
	return h.fetch(fetchCtx, r)
}

// hold judges the pins of a snapshot fetched for a task and keeps it behind the newest.
func (h *homeRepo) hold(ctx context.Context, snap githome.Snapshot) heldSkills {
	h.pinMu.Lock()
	pack, _, _ := h.withPins(ctx, snap)
	h.mu.Lock()
	h.pinMu.Unlock()
	h.keepBehind(snap, pack)
	h.mu.Unlock()
	return heldSkills{domain.Commit(snap.Commit), snap, pack}
}

// unreachableHome is a home commit a task is locked to that the home no longer gives.
type unreachableHome struct {
	commit domain.Commit
	err    error
}

func (e *unreachableHome) Error() string {
	return "the team home commit " + string(e.commit) + " the task is locked to cannot be fetched: " + e.err.Error()
}

// SkillsAt gives the skills of exactly the commit asked for, or of the newest for none.
func (h *homeRepo) SkillsAt(ctx context.Context, commit domain.Commit) (skillSet, error) {
	k, err := h.at(ctx, commit)
	if err != nil {
		return skillSet{}, err
	}
	return skillSet{Pack: k.pack, Commit: k.commit, Pins: pinsOf(k.home.Lock)}, nil
}

// pinsOf names the pins of a lock file as name repo@commit.
func pinsOf(lock []byte) []string {
	if lock == nil {
		return nil
	}
	entries, _ := yamlfile.SkillsLock(lock)
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name+" "+e.Repo.String()+"@"+e.Commit)
	}
	return out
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

func (h folderHome) SkillsAt(context.Context, domain.Commit) (skillSet, error) {
	return skillSet{Pack: h.skills()}, nil
}

// Unplaced of a folder home is none: its lock is never followed, which its skills' problem says.
func (folderHome) Unplaced(context.Context, domain.Commit) (string, error) { return "", nil }

// skills of a folder home leave out what its lock pins, and say so, since a folder has no App to fetch them with.
func (h folderHome) skills() skillpack.Pack {
	p := skillpack.ReadFS(h.files)
	if _, err := fs.Stat(h.files, skillpack.LockFile); err != nil {
		return p
	}
	return p.With(skillpack.Pack{Problem: "The pinned skills are not placed: " + skillpack.LockFile + " is read only from a home that PORTAL_HOME_REPO names."})
}

// SkillsAt of no home is no skills.
func (noSpecs) SkillsAt(context.Context, domain.Commit) (skillSet, error) { return skillSet{}, nil }

func (noSpecs) Unplaced(context.Context, domain.Commit) (string, error) { return "", nil }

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

// Skills is the archive of the task's skills and its repository's own, empty when the home has none, at the home
// commit the task is locked to.
func (s skills) Skills(ctx context.Context, id domain.TaskID, token string) ([]byte, error) {
	if !s.tokens.verifyTask(id, token) {
		return nil, domain.ErrBadToken
	}
	t, err := s.db.Load(ctx, id)
	if err != nil {
		return nil, err //nolint:wrapcheck // the web branches on domain.ErrNotFound
	}
	set, err := s.home.SkillsAt(ctx, homeOf(t))
	if err != nil {
		s.record(ctx, t, domain.NoteText(domain.PhaseSkillsPlaced, "none, "+err.Error()))
		return nil, fmt.Errorf("skills of task %s: %w", id, err)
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
// are given. A home not fetched yet is an error, so the start waits instead of skipping a line the repository has. A
// pinned skill left out refuses the start, so the task fails with why instead of running without it.
func setupLines(home skillSource) func(context.Context, domain.Task) (string, error) {
	return func(ctx context.Context, t domain.Task) (string, error) {
		if err := pinsPlaced(ctx, home, t); err != nil {
			return "", err
		}
		set, err := home.SkillsAt(ctx, homeOf(t))
		var gone *unreachableHome
		if errors.As(err, &gone) {
			return "", &machine.RefusedStart{Reason: gone.Error()}
		}
		if err != nil {
			return "", fmt.Errorf("setup line of task %s: %w", t.ID, err)
		}
		return set.Pack.SetupFor(string(t.Repo.Host), string(t.Repo.Path)), nil
	}
}

func pinsPlaced(ctx context.Context, home skillSource, t domain.Task) error {
	unplaced, err := home.Unplaced(ctx, homeOf(t))
	var gone *unreachableHome
	if errors.As(err, &gone) {
		return &machine.RefusedStart{Reason: gone.Error()}
	}
	if err != nil {
		return fmt.Errorf("pinned skills of task %s: %w", t.ID, err)
	}
	if unplaced != "" {
		return &machine.RefusedStart{Reason: unplaced}
	}
	return nil
}

// homeOf is the home commit the task reads its skills at: its spec's, else the one its lock took at its start.
func homeOf(t domain.Task) domain.Commit {
	if t.HomeCommit == "" && t.Lock != nil {
		return t.Lock.Home
	}
	return t.HomeCommit
}

// record writes a note on the task, once whatever the number of fetches. A task that has ended takes none.
func (s skills) record(ctx context.Context, t domain.Task, text string) {
	_, err := s.tasks.Report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: text})
	if err != nil && !errors.Is(err, domain.ErrRefused) {
		s.log.Warn("skills note not recorded", "task", t.ID, "err", err)
	}
}
