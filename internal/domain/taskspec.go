package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

type (
	SpecName        string
	PullRequestType string
)

// The pull request activity types a task spec may name.
const (
	PROpened         PullRequestType = "opened"
	PRSynchronize    PullRequestType = "synchronize"
	PRReopened       PullRequestType = "reopened"
	PRReadyForReview PullRequestType = "ready_for_review"
	PRClosed         PullRequestType = "closed"
)

var knownPullRequestTypes = map[PullRequestType]bool{
	PROpened: true, PRSynchronize: true, PRReopened: true, PRReadyForReview: true, PRClosed: true,
}

// DefaultPullRequestTypes are the types a pull_request entry without types listens to, the forge's own default.
var DefaultPullRequestTypes = []PullRequestType{PROpened, PRSynchronize, PRReopened}

const maxNameLen = 80

var (
	ErrBadTaskSpec = errors.New("bad saved task")
	inputName      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)
)

// ParseSpecName accepts the name a person gave a spec, which is shown as written: one line of at most
// 80 characters, with no space around it and no control character.
func ParseSpecName(s string) (SpecName, error) {
	if s == "" || s != strings.TrimSpace(s) || utf8.RuneCountInString(s) > maxNameLen || strings.ContainsFunc(s, unicode.IsControl) {
		return "", fmt.Errorf("%w: name %q is not one line of 1 to %d characters without space around it", ErrBadTaskSpec, s, maxNameLen)
	}
	return SpecName(s), nil
}

func CheckInputName(s string) error {
	if !inputName.MatchString(s) {
		return fmt.Errorf("%w: input name %q is not letters, digits, - and _", ErrBadTaskSpec, s)
	}
	return nil
}

func ParsePullRequestType(s string) (PullRequestType, error) {
	if t := PullRequestType(s); knownPullRequestTypes[t] {
		return t, nil
	}
	return "", fmt.Errorf("%w: unknown pull_request type %q", ErrBadTaskSpec, s)
}

// PullRequestOn starts a task on pull request activity. No types means DefaultPullRequestTypes. Repositories
// narrows the pull requests that start a task, and without it every repository the spec applies to counts. It
// never limits a Run or a schedule, which only the spec's own repositories limit.
type PullRequestOn struct {
	Types        []PullRequestType
	Repositories []Repo
}

// ScheduleOn starts a task on a cron schedule, read in Timezone, an IANA name, or in UTC when it is empty. Reading
// the cron and the zone is the file adapter's job, since the domain does no parsing of them.
type ScheduleOn struct {
	Cron     string
	Timezone string
}

// Input is a run input in the shape GitHub Actions has. Options are the values a choice allows.
type Input struct {
	Name        string
	Description string
	Default     *string
	Required    bool
	Type        InputType
	Options     []string
}

// DispatchOn lets a person start a task with Run, and keeps the inputs the spec declared.
type DispatchOn struct {
	Inputs []Input
}

// On lists what starts tasks of a spec.
type On struct {
	PullRequest      *PullRequestOn
	Schedule         []ScheduleOn
	WorkflowDispatch *DispatchOn
}

// Concurrency says what a newer event does to a task of the same spec and event group. With
// CancelInProgress it supersedes the older live tasks, and without it both go on.
type Concurrency struct {
	CancelInProgress bool
}

// TaskSpec is what a task spec file says. Prompt and ReviewPrompt are templates, filled by Fill, and an
// empty ReviewPrompt means no review step. Repositories narrows the repositories whose events apply,
// and empty means every allowed repository, except for a schedule: a schedule fires on the listed
// repositories only, so without the list it fires nothing.
type TaskSpec struct {
	Name         SpecName
	Repositories []Repo
	On           On
	Concurrency  Concurrency
	// Boxes is how many Boxes a task of this saved task holds at once, 0 when its text does not say.
	Boxes        int
	Prompt       string
	ReviewPrompt string
	// Harness is the launcher the spec's tasks run, empty for the settings' default.
	Harness string
	// Model is the model Harness runs on, empty for the launcher's own choice.
	Model string
	// Forge is the spec's permissions.forge entries. None gives its tasks no forge token.
	Forge []ForgeGrant
	// Hosts is the spec's permissions.hosts, read as a repo spec's hosts are. None adds no host to its tasks' Boxes.
	Hosts []HostAllow
	// Tasks is the spec's permissions.tasks: the saved tasks its runs may start, by name. None lets its runs start none.
	Tasks []SpecName
	// Results are the words its tasks' case tables write in their Result column, each with its outcome, in the spec's
	// order. None gives its tasks DefaultResultWords. It is read for one release: Validate refuses it together with
	// Outputs.
	Results ResultWords
	// Outputs are the outputs its tasks publish, each with its type. The zero value declares nothing.
	Outputs Declared
	// Notify names the sinks beyond the portal that its tasks' results are told in, each in the channel its repository
	// names. None tells no sink.
	Notify []NotifySink
}

// Validate refuses a spec that could not start a task: it needs a one-line name, at least one way to
// start, a prompt, whole and distinct repositories, known and distinct pull request types, distinct
// inputs, and prompts whose expressions are supported. A cron is checked where the file is read.
func (s TaskSpec) Validate() error {
	if err := s.validateShape(); err != nil {
		return err
	}
	if err := s.validatePrompts(); err != nil {
		return fmt.Errorf("%w: %s: %w", ErrBadTaskSpec, s.Name, err)
	}
	return nil
}

// validateShape is Validate without the check of the prompts' expressions.
func (s TaskSpec) validateShape() error {
	if _, err := ParseSpecName(string(s.Name)); err != nil {
		return err
	}
	if s.On.PullRequest == nil && len(s.On.Schedule) == 0 && s.On.WorkflowDispatch == nil {
		return fmt.Errorf("%w: %s has nothing in on", ErrBadTaskSpec, s.Name)
	}
	if strings.TrimSpace(s.Prompt) == "" {
		return fmt.Errorf("%w: %s has no prompt", ErrBadTaskSpec, s.Name)
	}
	if err := ValidateGrants(s.Forge); err != nil {
		return fmt.Errorf("%s: %w", s.Name, err)
	}
	for _, check := range []func() error{s.Results.Validate, s.validateResultsOrOutputs, s.validateRepositories, s.validateBoxes, s.On.validate} {
		if err := check(); err != nil {
			return fmt.Errorf("%w: %s: %w", ErrBadTaskSpec, s.Name, err)
		}
	}
	return nil
}

func (s TaskSpec) validateResultsOrOutputs() error {
	if len(s.Results) > 0 && !s.Outputs.None() {
		return errors.New("results and outputs are both here: results goes away, so write its words under of in a choice column and point check.from at it")
	}
	return nil
}

func (s TaskSpec) validateBoxes() error {
	if s.Boxes < 0 || s.Boxes > MaxBoxes {
		return fmt.Errorf("holds %d Boxes, from 0 to %d", s.Boxes, MaxBoxes)
	}
	return nil
}

func (s TaskSpec) validateRepositories() error { return validateRepos(s.Repositories) }

func validateRepos(repos []Repo) error {
	seen := make(map[Repo]bool, len(repos))
	for _, r := range repos {
		if !r.Complete() || seen[r] {
			return fmt.Errorf("incomplete or repeated repository %q", r)
		}
		seen[r] = true
	}
	return nil
}

func (s TaskSpec) validatePrompts() error {
	if err := CheckTemplate(s.Prompt); err != nil {
		return fmt.Errorf("prompt: %w", err)
	}
	if err := CheckTemplate(s.ReviewPrompt); err != nil {
		return fmt.Errorf("review: %w", err)
	}
	return nil
}

func (o On) validate() error {
	if err := o.PullRequest.validate(); err != nil {
		return err
	}
	if err := o.WorkflowDispatch.validate(); err != nil {
		return err
	}
	return o.unattended()
}

func (p *PullRequestOn) validate() error {
	if p == nil {
		return nil
	}
	if err := validateRepos(p.Repositories); err != nil {
		return err
	}
	seen := make(map[PullRequestType]bool, len(p.Types))
	for _, typ := range p.Types {
		if !knownPullRequestTypes[typ] || seen[typ] {
			return fmt.Errorf("unknown or repeated pull_request type %q", typ)
		}
		seen[typ] = true
	}
	return nil
}

func (d *DispatchOn) validate() error {
	if d == nil {
		return nil
	}
	seen := make(map[string]bool, len(d.Inputs))
	for _, in := range d.Inputs {
		if CheckInputName(in.Name) != nil || seen[in.Name] {
			return fmt.Errorf("invalid or repeated input name %q", in.Name)
		}
		if err := in.Check(); err != nil {
			return err
		}
		seen[in.Name] = true
	}
	return nil
}

// Words are the result words of the spec's tasks: the check column's when check.from is declared, else Results or the
// default words.
func (s TaskSpec) Words() ResultWords {
	if words := s.Outputs.CheckWords(); words != nil {
		return words
	}
	return s.Results.OrDefault()
}

// Prompts are a spec's prompt and review prompt with their expressions filled in.
type Prompts struct {
	Prompt       string
	ReviewPrompt string
}

// Fill fills both prompts from the event's raw JSON payload and the run inputs.
func (s TaskSpec) Fill(payload json.RawMessage, inputs map[string]string) (Prompts, error) {
	prompt, err := FillTemplate(s.Prompt, payload, inputs)
	if err != nil {
		return Prompts{}, fmt.Errorf("prompt: %w", err)
	}
	review, err := FillTemplate(s.ReviewPrompt, payload, inputs)
	if err != nil {
		return Prompts{}, fmt.Errorf("review: %w", err)
	}
	return Prompts{Prompt: prompt, ReviewPrompt: review}, nil
}
