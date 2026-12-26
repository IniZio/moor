package task_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
)

// promptSettings is what a repository's settings say about the access its prompts start with.
type promptSettings struct {
	grants  []domain.ForgeGrant
	version int
	err     error
	asked   []domain.Repo
}

func (p *promptSettings) read(_ context.Context, repo domain.Repo) ([]domain.ForgeGrant, int, error) {
	p.asked = append(p.asked, repo)
	return p.grants, p.version, p.err
}

func startedWith(t *testing.T, p *promptSettings) *harness {
	t.Helper()
	mem := tasktest.NewMemory()
	clock := tasktest.NewClock(time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC))
	c := cfg
	c.PromptForge = p.read
	return &harness{t: t, mem: mem, clock: clock, svc: task.New(mem, clock, c), repo: app}
}

func grantedActions(got domain.Task) []domain.ForgeAction {
	var out []domain.ForgeAction
	for _, r := range got.Repos {
		if r.Repo == app {
			out = append(out, r.Actions...)
		}
	}
	slices.Sort(out)
	return out
}

func noteTexts(h *harness, id domain.TaskID) []string {
	var out []string
	for _, row := range h.mem.Events(id) {
		var d domain.NoteData
		if row.Kind == domain.KindNote && json.Unmarshal(row.Data, &d) == nil {
			out = append(out, d.Text)
		}
	}
	return out
}

type accessCase struct {
	settings *promptSettings
	grants   []domain.ForgeGrant
	want     []domain.ForgeAction
	note     string
}

// check starts a prompt on app with no access picked and reads back what the task may do, the note and its own spec.
func (c accessCase) check(t *testing.T) {
	t.Helper()
	h := startedWith(t, c.settings)
	out := h.ok(h.svc.StartByPerson(h.ctx(), task.StartInput{ID: "t1", Repo: app, Prompt: "look", By: "ann", RepoDefault: true}))
	if got := grantedActions(out.Task); !slices.Equal(got, c.want) {
		t.Errorf("the task may %v, want %v", got, c.want)
	}
	if got := noteTexts(h, "t1"); !slices.Equal(got, []string{c.note}) {
		t.Errorf("notes %q, want %q", got, c.note)
	}
	want := domain.OwnSpecText(domain.OwnSpecForm{Prompt: "look", Forge: c.grants})
	if specs := h.mem.Specs(); len(specs) != 1 || specs[0].Text != want {
		t.Errorf("the task's own spec %+v, want the text\n%s", specs, want)
	}
}

func TestAStartWithNoAccessPickedTakesTheRepositoryPromptSettings(t *testing.T) {
	set := []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}}}
	read := []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	none := []domain.ForgeGrant{{Here: true}}
	unset := "starting access read, none set in acme/app settings"
	cases := map[string]accessCase{
		"the settings name access":       {&promptSettings{grants: set, version: 7}, set, []domain.ForgeAction{domain.ForgePush, domain.ForgeRead}, "starting access from acme/app settings v7"},
		"the settings set none":          {&promptSettings{grants: none, version: 7}, none, nil, "starting access from acme/app settings v7"},
		"the settings say nothing":       {&promptSettings{version: 7}, read, []domain.ForgeAction{domain.ForgeRead}, unset},
		"the repository has no settings": {&promptSettings{}, read, []domain.ForgeAction{domain.ForgeRead}, unset},
	}
	for name, c := range cases {
		t.Run(name, c.check)
	}
}

func TestARepoDefaultStartKeepsDevseedAndPickedStartsUnchanged(t *testing.T) {
	p := &promptSettings{grants: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgePush}}}, version: 3}
	h := startedWith(t, p)
	bare := h.ok(h.svc.StartByPerson(h.ctx(), task.StartInput{ID: "dev", Repo: app, Prompt: "look", By: "ann"})).Task
	picked := h.ok(h.svc.StartByPerson(h.ctx(), task.StartInput{
		ID: "picked", Repo: app, Prompt: "look", By: "ann", Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeLabel}}},
	})).Task
	if got := grantedActions(bare); len(got) != 0 {
		t.Errorf("a start that picked nothing and asked for no default may %v, want none", got)
	}
	if got := grantedActions(picked); !slices.Equal(got, []domain.ForgeAction{domain.ForgeLabel}) {
		t.Errorf("a start that picked label may %v", got)
	}
	if len(p.asked) != 0 || len(noteTexts(h, "dev")) != 0 {
		t.Errorf("the settings were read %d times and left notes %q, want neither", len(p.asked), noteTexts(h, "dev"))
	}
}

func TestAStartWhoseRepositorySettingsDoNotReadFailsAndMakesNoTask(t *testing.T) {
	bad := &domain.InvalidSettingsError{Problems: []domain.SettingsProblem{{Line: 4, Message: "unknown key \"x\""}}}
	h := startedWith(t, &promptSettings{err: bad})
	_, err := h.svc.StartByPerson(h.ctx(), task.StartInput{ID: "t1", Repo: app, Prompt: "look", By: "ann", RepoDefault: true})
	var unread *task.RepoSettingsError
	if !errors.As(err, &unread) {
		t.Fatalf("err = %v, want a *task.RepoSettingsError", err)
	}
	want := "acme/app's settings do not read (line 4: unknown key \"x\"). Fix them on Repositories, then start again."
	if unread.Error() != want {
		t.Errorf("the person reads %q, want %q", unread.Error(), want)
	}
	if n := len(h.mem.Tasks()); n != 0 {
		t.Errorf("%d tasks made, want none and no fallback to read", n)
	}
}

func TestAStartWhoseRepositorySettingsCannotBeReadAtAllFailsPlainly(t *testing.T) {
	h := startedWith(t, &promptSettings{err: errors.New("the database is down")})
	_, err := h.svc.StartByPerson(h.ctx(), task.StartInput{ID: "t1", Repo: app, Prompt: "look", By: "ann", RepoDefault: true})
	var unread *task.RepoSettingsError
	if err == nil || errors.As(err, &unread) || !strings.Contains(err.Error(), "the database is down") || len(h.mem.Tasks()) != 0 {
		t.Errorf("err = %v with %d tasks, want the store's error and no task", err, len(h.mem.Tasks()))
	}
}

// A Try arm, an event start and a Prepare task name their own access; none of them takes what the settings give prompts.
func TestATryArmAnEventStartAndAPrepareTaskNeverReadTheRepositoryPromptSettings(t *testing.T) {
	p := &promptSettings{grants: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgePush}}}, version: 3}
	h := startedWith(t, p)
	label := []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeLabel}}}
	event := task.EventInput{ID: "e1", Repo: app, Spec: spec, Event: domain.Event{Source: source, Group: "g", Rev: "r1"}, Prompt: "p", Forge: label}
	arm := event
	arm.ID, arm.ArmRun, arm.DraftOf = "arm1", "arm1", spec.Name
	got := map[string]domain.Task{
		"event start": h.ok(h.svc.StartByEvent(h.ctx(), event)).Task,
		"Try arm":     h.ok(h.svc.StartByEvent(h.ctx(), arm)).Task,
	}
	for name, tk := range got {
		if actions := grantedActions(tk); !slices.Equal(actions, []domain.ForgeAction{domain.ForgeLabel}) {
			t.Errorf("%s: the task may %v, want [label]", name, actions)
		}
	}
	prep := h.ok(h.svc.StartPrepare(h.ctx(), domain.PrepareStart{ID: "p1", Repo: app, Commit: "c1", By: "ann", Prompt: "prepare", Mark: domain.Prepare{Machine: "m1", Key: "k1"}})).Task
	if actions := grantedActions(prep); !slices.Equal(actions, []domain.ForgeAction{domain.ForgeRead}) {
		t.Errorf("Prepare: the task may %v, want [read]", actions)
	}
	if len(p.asked) != 0 {
		t.Errorf("the settings were read %d times, want never", len(p.asked))
	}
}
