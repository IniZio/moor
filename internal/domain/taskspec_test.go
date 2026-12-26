package domain_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func fullSpec() domain.TaskSpec {
	return domain.TaskSpec{
		Name:         "pr-evidence",
		Repositories: []domain.Repo{{Host: "forge.example", Path: "acme/app"}, {Host: "forge.example", Path: "acme/api"}},
		On: domain.On{
			PullRequest:      &domain.PullRequestOn{Types: []domain.PullRequestType{domain.PROpened, domain.PRSynchronize}},
			Schedule:         []domain.ScheduleOn{{Cron: "0 9 * * 1"}},
			WorkflowDispatch: &domain.DispatchOn{},
		},
		Concurrency:  domain.Concurrency{CancelInProgress: true},
		Prompt:       "show {{.Title}}",
		ReviewPrompt: "check it",
	}
}

func TestASavedTaskWithBoxesBeyondTheLimitIsRefused(t *testing.T) {
	for boxes, ok := range map[int]bool{-1: false, 0: true, 1: true, domain.MaxBoxes: true, domain.MaxBoxes + 1: false} {
		s := fullSpec()
		s.Boxes = boxes
		if err := s.Validate(); (err == nil) != ok {
			t.Errorf("boxes %d: err = %v, want ok %v", boxes, err, ok)
		}
	}
}

func TestATaskHoldsAtLeastOneSlot(t *testing.T) {
	for boxes, want := range map[int]int{0: 1, 1: 1, 2: 2, domain.MaxBoxes: domain.MaxBoxes} {
		if got := (domain.Task{Boxes: boxes}).Slots(); got != want {
			t.Errorf("boxes %d hold %d slots, want %d", boxes, got, want)
		}
	}
}

func TestTaskSpecValidate(t *testing.T) {
	if err := fullSpec().Validate(); err != nil {
		t.Fatalf("a full spec: %v", err)
	}
	for name, ok := range map[string]domain.TaskSpec{
		"only a pull request":      {Name: "a", On: domain.On{PullRequest: &domain.PullRequestOn{}}, Prompt: "p"},
		"only a schedule":          {Name: "a", On: domain.On{Schedule: []domain.ScheduleOn{{Cron: "*/5 * * * *"}}}, Prompt: "p"},
		"only a manual run":        {Name: "a", On: domain.On{WorkflowDispatch: &domain.DispatchOn{}}, Prompt: "p"},
		"cron with extra spaces":   {Name: "a", On: domain.On{Schedule: []domain.ScheduleOn{{Cron: " 0  9 * *  1 "}}}, Prompt: "p"},
		"a name as people write":   {Name: "PR evidence", On: domain.On{WorkflowDispatch: &domain.DispatchOn{}}, Prompt: "p"},
		"a name in another script": {Name: "審查 證據", On: domain.On{WorkflowDispatch: &domain.DispatchOn{}}, Prompt: "p"},
	} {
		if err := ok.Validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := map[string]func(*domain.TaskSpec){
		"no name":           func(s *domain.TaskSpec) { s.Name = "" },
		"space around name": func(s *domain.TaskSpec) { s.Name = " a" },
		"two-line name":     func(s *domain.TaskSpec) { s.Name = "a\nb" },
		"long name":         func(s *domain.TaskSpec) { s.Name = domain.SpecName(strings.Repeat("a", 81)) },
		"nothing in on":     func(s *domain.TaskSpec) { s.On = domain.On{} },
		"blank prompt":      func(s *domain.TaskSpec) { s.Prompt = " \n" },
		"unknown type":      func(s *domain.TaskSpec) { s.On.PullRequest.Types = []domain.PullRequestType{"merged"} },
		"empty type":        func(s *domain.TaskSpec) { s.On.PullRequest.Types = []domain.PullRequestType{""} },
		"repeated type": func(s *domain.TaskSpec) {
			s.On.PullRequest.Types = []domain.PullRequestType{domain.PROpened, domain.PROpened}
		},
		"repository without a host": func(s *domain.TaskSpec) { s.Repositories = []domain.Repo{{Path: "acme/app"}} },
		"repository without a path": func(s *domain.TaskSpec) { s.Repositories = []domain.Repo{{Host: "forge.example"}} },
		"repeated repository": func(s *domain.TaskSpec) {
			s.Repositories = []domain.Repo{{Host: "forge.example", Path: "acme/app"}, {Host: "forge.example", Path: "acme/app"}}
		},
		"event repository without a path": func(s *domain.TaskSpec) {
			s.On.PullRequest.Repositories = []domain.Repo{{Host: "forge.example"}}
		},
		"repeated event repository": func(s *domain.TaskSpec) {
			s.On.PullRequest.Repositories = []domain.Repo{{Host: "forge.example", Path: "acme/app"}, {Host: "forge.example", Path: "acme/app"}}
		},
		"repeated input": func(s *domain.TaskSpec) {
			s.On.WorkflowDispatch.Inputs = []domain.Input{{Name: "env"}, {Name: "env"}}
		},
		"input name with a dot": func(s *domain.TaskSpec) {
			s.On.WorkflowDispatch.Inputs = []domain.Input{{Name: "a.b"}}
		},
		"unsupported expression": func(s *domain.TaskSpec) { s.Prompt = "go ${{ secrets.x }}" },
		"unsupported review":     func(s *domain.TaskSpec) { s.ReviewPrompt = "go ${{ env.x }}" },
	}
	for name, mutate := range bad {
		s := fullSpec()
		mutate(&s)
		if err := s.Validate(); !errors.Is(err, domain.ErrBadTaskSpec) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestResultsAndOutputsTogetherRefused(t *testing.T) {
	outputs, errs := domain.DeclareOutputs(casesDecl(), "cases.result")
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	s := fullSpec()
	s.Results = domain.ResultWords{{Word: "Ok", Outcome: domain.OutcomePass}}
	s.Outputs = outputs
	err := s.Validate()
	if !errors.Is(err, domain.ErrBadTaskSpec) ||
		!strings.Contains(err.Error(), "results and outputs are both here: results goes away, so write its words under of in a choice column and point check.from at it") {
		t.Errorf("Validate = %v, want the refusal of results with outputs", err)
	}

	s.Results = nil
	if err := s.Validate(); err != nil {
		t.Errorf("outputs alone are refused: %v", err)
	}
	if got := s.Words().List(); got != "Pass, Looks off, Fail, Blocked" {
		t.Errorf("Words with check.from = %q, want the check column's words", got)
	}

	s.Outputs = domain.Declared{}
	s.Results = domain.ResultWords{{Word: "Ok", Outcome: domain.OutcomePass}}
	if got := s.Words().List(); got != "Ok" {
		t.Errorf("Words with results = %q", got)
	}
	s.Results = nil
	if got := s.Words().List(); got != domain.DefaultResultWords.List() {
		t.Errorf("Words with nothing = %q, want the default words", got)
	}
	noCheck, _ := domain.DeclareOutputs(casesDecl(), "")
	s.Outputs = noCheck
	if got := s.Words().List(); got != domain.DefaultResultWords.List() {
		t.Errorf("Words with outputs and no check = %q, want the default words", got)
	}
}
