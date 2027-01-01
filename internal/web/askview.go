package web

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// askState is where an ask stands on the Run page: open while it waits, then answered, superseded by a relaunch, or
// left unanswered when the task ended first.
type askState string

const (
	askOpen       askState = "open"
	askAnswered   askState = "answered"
	askSuperseded askState = "superseded"
	askUnanswered askState = "unanswered"
	// askProposed is a proposed home change, which no one answers: a person merges or drops its pull request.
	askProposed askState = "proposed"
	// askRevert is a held-out revert waiting for a person to merge or drop its branch.
	askRevert askState = "revert"
	// askSpec is a proposed repository spec change waiting for a person to apply or drop it; askStale is one whose
	// Apply found the spec moved on past its base.
	askSpec  askState = "spec"
	askStale askState = "stale"
)

type askView struct {
	ID      string
	Text    string
	Options []string
	At      string
	// Proposal is an ask that proposes a change, not a question.
	Proposal bool
	// Until is when an open ask expires, and is empty when nothing ends the wait.
	Until string
	State askState
	// Short is the question up to its first question mark, for the history line; Note says how it ended.
	Short          string
	Note           string
	Change, Branch string
	// To is who the ask reaches, empty when the portal keeps no levels.
	To string
	// ToMe says the viewer is among those the ask reaches, which the card's mark shows.
	ToMe bool
	// ToNames are the people the ask reaches, for the status line of a viewer it does not reach.
	ToNames []string
	// Base is the spec version a proposal is over, and Cut its change from it, cut to what changes and the keys it sits
	// under. Spec names the document it changes, and Reach says what applying it changes.
	Base  int
	Cut   []cutRow
	Spec  string
	Reach string
	// Access says, a line each, how applying a proposal of the task's own spec moves its forge access.
	Access []string
	// Refusal is why Apply would be refused, as the page says it, empty when it would not be. Access then holds the
	// line the MCP reply gives, and the page shows Refusal in place of Access and Reach, with Apply off.
	Refusal string
	// Also says what Allow for prompts here adds besides Apply, empty when the proposal is not offered it.
	Also string
}

// accessApart is the access lines the card lists, none when Apply is refused, as the refusal then stands in their place.
func (v askView) accessApart() []string {
	if v.Refusal != "" {
		return nil
	}
	return v.Access
}

// reachApart is what applying the proposal reaches, empty when Apply is refused, as nothing is applied.
func (v askView) reachApart() string {
	if v.Refusal != "" {
		return ""
	}
	return v.Reach
}

// The MCP reply passes no agent, so its notes keep saying "the agent"; a page passes the task's.
func asksOf(t domain.Task, list []domain.Ask, names personNames, now time.Time, agent string) []askView {
	out := make([]askView, 0, len(list))
	for _, a := range list {
		v := askView{ID: strconv.FormatInt(a.ID, 10), Text: a.Text, Options: a.Options, At: hhmm(a.Created), Short: shortAsk(a.Text), Proposal: a.Kind != domain.AskQuestion}
		if specView(t, a, &v, now) {
			out = append(out, v)
			continue
		}
		switch {
		case a.Revert() && !a.Answered:
			v.State, v.Branch = askRevert, a.Branch
		case a.Kind == domain.AskPropose && !a.Revert() && a.Spec == nil:
			v.State, v.Change, v.Branch = askProposed, a.Change, a.Branch
		case a.Answered:
			v.State, v.Note = askAnswered, answeredNote(a, names, agent)
		case a.Superseded:
			v.State, v.Note = askSuperseded, "superseded: "+agentOr(agent, "the agent")+" was relaunched"
		case t.State == domain.Unanswered:
			v.State, v.Note = askUnanswered, "nobody answered in time"
		case t.Ended():
			v.State, v.Note = askUnanswered, "unanswered: the task ended"
		default:
			v.State = askOpen
			if !t.Deadline.IsZero() {
				v.Until = "open until " + when(t.Deadline)
			}
		}
		out = append(out, v)
	}
	return out
}

// specView sets the state of a spec proposal of t that is open, stale, expired or left when t ended, and says whether
// it did. An applied or dropped one shows as answered.
func specView(t domain.Task, a domain.Ask, v *askView, now time.Time) bool {
	if a.Spec == nil {
		return false
	}
	v.Short = domain.FirstLine(a.Text)
	v.Spec = specTitle(*a.Spec)
	what := "this repository's settings"
	switch {
	case a.Spec.Kind().OfTaskSpec():
		what = "the saved task"
	case a.Spec.Kind() == domain.SettingsKind:
		what = "the organisation settings"
	case a.Spec.Kind() == domain.BoxKind:
		what = "this Box's lines"
	}
	switch {
	case a.Answer == domain.StaleAnswer:
		v.State, v.Note = askStale, fmt.Sprintf("stale: %s moved on past v%d", what, a.Spec.Base)
	case a.Expired(now):
		v.State, v.Note = askUnanswered, "nobody answered in time"
	case !a.Answered && a.Spec.Kind().OfTaskSpec() && !a.Taskless() && !t.State.Live() && !a.Kind.AfterEnd():
		v.State, v.Note = askUnanswered, "unanswered: the task ended, so its change can no longer be applied"
	case !a.Answered:
		v.State, v.Base, v.Options = askSpec, a.Spec.Base, []string{domain.ApplyAnswer, domain.DropAnswer}
		if !a.Expires.IsZero() {
			v.Until = "open until " + when(a.Expires)
		}
	default:
		return false
	}
	return true
}

// specTitle is how the run page names the document a spec proposal changes: the task's own as this task.
func specTitle(c domain.SpecChange) string {
	switch c.Kind() {
	case domain.TaskSpecKind:
		return "this task"
	case domain.SettingsKind:
		return "the organisation settings"
	case domain.RepoSpecKind:
		return "this repository's settings"
	case domain.BoxKind:
		return "this Box's lines"
	case domain.SavedTaskKind:
	}
	return "saved task " + c.File
}

// answeredNote is the answer and who gave it, and why it did not reach the agent when it did not.
func answeredNote(a domain.Ask, names personNames, agent string) string {
	note := a.Answer + " · " + answeredBy(a.By, names)
	if a.Answer == domain.AllowPromptsAnswer && a.Decision != "" {
		note += " · " + a.Decision
	}
	switch {
	case a.Delivery == domain.AnswerUndelivered:
		note += " · not sent to " + agentOr(agent, "the agent") + ": " + a.Undelivered
	case a.Delivery == domain.AnswerDue && a.Undelivered != "":
		note += " · " + a.Undelivered
	}
	return note
}

func answeredBy(p domain.Person, names personNames) string {
	if p == domain.TerminalPerson {
		return "typed in the terminal"
	}
	return names.label(p)
}

// changeName names a proposal's pull request by its number, or by its link when that has none.
func changeName(link string) string {
	if _, n, ok := strings.Cut(link, "/pull/"); ok && n != "" {
		return "pull request #" + n
	}
	return link
}

func shortAsk(text string) string { return domain.FirstQuestion(text) }

// asks lists a task's asks for its Run page, none when the portal keeps no asks or cannot read them now.
func (s *server) asks(ctx context.Context, t domain.Task) []askView {
	views, err := s.askViews(ctx, t, t.Harness)
	if err != nil {
		return nil
	}
	return views
}

// askViews lists a task's asks as its Run page shows them, their notes naming agent, and fails when the portal cannot
// read them.
func (s *server) askViews(ctx context.Context, t domain.Task, agent string) ([]askView, error) {
	if s.deps.Asks == nil {
		return nil, nil
	}
	list, err := s.deps.Asks.List(ctx, t.ID)
	if err != nil {
		return nil, fmt.Errorf("asks of %s: %w", t.ID, err)
	}
	var by []domain.Person
	for _, a := range list {
		by = append(by, a.By)
	}
	views := asksOf(t, list, s.namesOf(ctx, by...), s.now(), agent)
	for i := range views {
		views[i].ToMe = true
	}
	s.specDiffs(ctx, t, list, views)
	if s.deps.Notify == nil {
		return views, nil
	}
	aud, names, err := s.audience(ctx, []domain.Task{t})
	if err != nil {
		return views, nil
	}
	reachTo(views, list, t, aud, names, personOf(ctx))
	return views, nil
}

// askAudience says who an ask reaches.
type askAudience interface {
	AskTo(domain.Task, domain.Ask) domain.AskReach
}

// reachTo says, on each ask that still waits on a person, who it reaches and whether that is the viewer.
func reachTo(views []askView, list []domain.Ask, t domain.Task, aud askAudience, names personNames, viewer domain.Person) {
	for i, a := range list {
		if views[i].State == askOpen || views[i].State == askProposed || views[i].State == askRevert || views[i].State == askSpec {
			reach := aud.AskTo(t, a)
			views[i].To = toLine(reach, t, names)
			views[i].ToMe = reach.Names(viewer)
			for _, r := range reach.To {
				views[i].ToNames = append(views[i].ToNames, names.label(r.Person))
			}
		}
	}
}

// specDiffs shows each open spec proposal as its change from its base version, and a task spec one with what it reaches.
func (s *server) specDiffs(ctx context.Context, t domain.Task, list []domain.Ask, views []askView) {
	for i, a := range list {
		if views[i].State == askSpec {
			s.fillSpecDiff(ctx, t, *a.Spec, &views[i])
		}
	}
}

// fillSpecDiff sets the diff of the open spec proposal c, and for a task spec what it reaches.
func (s *server) fillSpecDiff(ctx context.Context, t domain.Task, c domain.SpecChange, v *askView) {
	var diff []domain.DiffLine
	defer func() { v.Cut = diffCut(diff) }()
	switch c.Kind() {
	case domain.SavedTaskKind, domain.TaskSpecKind:
		if s.deps.TaskSpecs != nil {
			diff, _ = s.deps.TaskSpecs.DiffFrom(ctx, c.File, c.Base, c.Text)
			s.fillTaskSpec(ctx, t, c, v)
		}
	case domain.RepoSpecKind:
		if _, ok := c.Settings(t).Repo(); ok && s.deps.RepoSpecs != nil {
			diff, _ = s.deps.RepoSpecs.DiffFrom(ctx, c.Settings(t), c.Base, c.Text)
			v.Access = s.linkLines(ctx, c)
		}
	case domain.SettingsKind:
		if s.deps.Settings != nil {
			diff, _ = s.deps.Settings.DiffFrom(ctx, c.Base, c.Text)
		}
	case domain.BoxKind:
		if s.deps.TaskSpecs != nil {
			diff, _ = s.deps.TaskSpecs.DiffFrom(ctx, c.File, c.Base, c.Text)
		}
		v.Access = []string{"It gives this Box more access, so only the person who made the Box applies it."}
	}
}

// fillTaskSpec sets what applying the task spec proposal c reaches and how it moves t's access, and offers Allow for
// prompts here beside Apply when it may be pressed.
func (s *server) fillTaskSpec(ctx context.Context, t domain.Task, c domain.SpecChange, v *askView) {
	v.Reach = s.reach(ctx, t, c)
	var changes []domain.GrantChange
	v.Access, v.Refusal, changes = s.access(ctx, t, c)
	if added, ok := domain.PromptsAdded(t, c, changes); ok && v.Refusal == "" {
		v.Also = domain.PromptsAlso(t.Repo, added)
		v.Options = []string{domain.ApplyAnswer, domain.AllowPromptsAnswer, domain.DropAnswer}
	}
}

// access is how applying c moves t's access, from the grants and hosts that Apply writes: none for an ended task,
// whose Apply moves no access. The second result is the refusal when Apply would refuse the proposal, as applyTaskSpec
// does for text that no longer reads or access the task cannot take, else empty. The third is how its grants move.
func (s *server) access(ctx context.Context, t domain.Task, c domain.SpecChange) (lines []string, refusal string, changes []domain.GrantChange) {
	if !t.State.Live() {
		return nil, "", nil
	}
	spec, err := s.deps.TaskSpecs.Own(c.Text)
	if err != nil {
		return []string{"The proposed text no longer reads, so Apply refuses it."}, cannotApply(err), nil
	}
	_, changes, err = t.AccessChange(spec.Forge)
	if err != nil {
		return []string{"Apply refuses it: " + err.Error()}, cannotApply(err), nil
	}
	hosts, err := s.deps.TaskSpecs.HostLines(ctx, c.File, c.Base, c.Text)
	if err != nil {
		return []string{"The hosts it changes cannot be read: " +
			renderWords(ctx, err, "moor could not read the version it was proposed on", "hosts of a proposal not read", "task", t.ID)}, "", changes
	}
	return domain.AccessLines(changes, hosts), "", changes
}

// cannotApply is the page's line for a proposal Apply refuses, led the same way whatever refuses it, with the reason in
// the refusing check's own words: its problems, without the wrapping that names the check.
func cannotApply(err error) string {
	why := strings.TrimPrefix(err.Error(), domain.ErrBadTaskSpec.Error()+": ")
	if invalid, ok := errors.AsType[*domain.InvalidSettingsError](err); ok {
		why = strings.TrimPrefix(invalid.Error(), "invalid settings: ")
	}
	return "This proposal cannot be applied: " + strings.TrimSuffix(why, ".") + "."
}

// reach says what applying a task spec change to t changes: this task's permissions while it lives, whose other changes
// reach only tasks that start later, and only those for an ended task.
func (s *server) reach(ctx context.Context, t domain.Task, c domain.SpecChange) string {
	if !t.State.Live() {
		return "It applies to tasks that start from now on."
	}
	const permissions = "Its permissions reach this task once applied."
	if only, err := s.deps.TaskSpecs.PermissionsOnly(ctx, c.File, c.Base, c.Text); err != nil || !only {
		return permissions + " Its other changes are saved but do not change this task."
	}
	return permissions
}
