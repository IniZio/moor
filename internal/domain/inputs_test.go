package domain_test

import (
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func text(s string) *string { return &s }

// deployInputs are the inputs of a deploy saved task: a choice with a default, a required note, a boolean and a number.
func deployInputs() []domain.Input {
	return []domain.Input{
		{Name: "env", Type: domain.InputChoice, Options: []string{"staging", "production"}, Default: text("staging")},
		{Name: "note", Required: true},
		{Name: "dry_run", Type: domain.InputBoolean},
		{Name: "shards", Type: domain.InputNumber, Default: text("2")},
	}
}

func TestResolvedInputsTakeTheGivenValuesThenTheDefaultsThenEmptyText(t *testing.T) {
	got, err := domain.ResolveInputs(deployInputs(), map[string]string{"note": "the cart", "dry_run": "true"})
	want := map[string]string{"env": "staging", "note": "the cart", "dry_run": "true", "shards": "2"}
	if err != nil || !maps.Equal(got, want) {
		t.Fatalf("got %v, %v, want %v", got, err, want)
	}
	got, err = domain.ResolveInputs([]domain.Input{{Name: "focus"}}, nil)
	if err != nil || !maps.Equal(got, map[string]string{"focus": ""}) {
		t.Errorf("an optional input with no default and no value: got %v, %v, want empty text as GitHub gives", got, err)
	}
}

func TestInputsAStartCannotUseAreRefusedNamingTheInputAndWhatTheSavedTaskDeclares(t *testing.T) {
	for _, c := range []struct {
		name  string
		given map[string]string
		why   string
	}{
		{"unknown name", map[string]string{"note": "x", "branch": "main"}, `there is no input "branch"`},
		{"missing required", map[string]string{"env": "production"}, `input "note" is required`},
		{"outside the options", map[string]string{"note": "x", "env": "qa"}, `input "env": "qa" is not one of "staging", "production"`},
		{"not a boolean", map[string]string{"note": "x", "dry_run": "yes"}, `input "dry_run": "yes" is not true or false`},
		{"not a number", map[string]string{"note": "x", "shards": "two"}, `input "shards": "two" is not a number`},
	} {
		_, err := domain.ResolveInputs(deployInputs(), c.given)
		var bad *domain.InputsError
		if !errors.As(err, &bad) {
			t.Errorf("%s: err = %v, want an InputsError", c.name, err)
			continue
		}
		msg := err.Error()
		for _, want := range []string{c.why, "env (choice of staging, production; default staging)", "note (string, required)", "dry_run (boolean)", "shards (number; default 2)"} {
			if !strings.Contains(msg, want) {
				t.Errorf("%s: %q lacks %q", c.name, msg, want)
			}
		}
	}
}

func TestInputsGivenToASavedTaskThatDeclaresNoneAreRefusedSayingSo(t *testing.T) {
	_, err := domain.ResolveInputs(nil, map[string]string{"env": "staging"})
	if err == nil || !strings.Contains(err.Error(), "declares no inputs") {
		t.Errorf("err = %v, want one that says the saved task declares no inputs", err)
	}
	if got, err := domain.ResolveInputs(nil, nil); err != nil || len(got) != 0 {
		t.Errorf("no inputs declared or given: got %v, %v", got, err)
	}
}

func dispatchSpec(in ...domain.Input) domain.TaskSpec {
	return domain.TaskSpec{Name: "Deploy", On: domain.On{WorkflowDispatch: &domain.DispatchOn{Inputs: in}}, Prompt: "Deploy to ${{ inputs.env }}."}
}

func TestCheckRefusesAnInputTypeAChoiceOrADefaultThatCouldNeverStart(t *testing.T) {
	for _, c := range []struct {
		name string
		in   domain.Input
		want string
	}{
		{"unknown type", domain.Input{Name: "env", Type: "environment"}, "string, choice, boolean and number"},
		{"choice with no options", domain.Input{Name: "env", Type: domain.InputChoice}, `input "env" is a choice with no options`},
		{"default outside options", domain.Input{Name: "env", Type: domain.InputChoice, Options: []string{"staging"}, Default: text("qa")}, `"qa" is not one of "staging"`},
		{"default not a boolean", domain.Input{Name: "dry_run", Type: domain.InputBoolean, Default: text("yes")}, "not true or false"},
		{"default not a number", domain.Input{Name: "shards", Type: domain.InputNumber, Default: text("two")}, "not a number"},
	} {
		err := dispatchSpec(c.in).Validate()
		if !errors.Is(err, domain.ErrBadTaskSpec) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want a bad saved task naming %q", c.name, err, c.want)
		}
	}
	if err := dispatchSpec(deployInputs()...).Validate(); err != nil {
		t.Errorf("the deploy inputs: %v", err)
	}
}

func TestARequiredInputWithNoDefaultLeavesASavedTaskToStartOnlyByHandOrFromATask(t *testing.T) {
	s := dispatchSpec(domain.Input{Name: "note", Required: true})
	if err := s.Validate(); err != nil {
		t.Fatalf("by hand only: %v", err)
	}
	for name, on := range map[string]func(*domain.On){
		"schedule":     func(o *domain.On) { o.Schedule = []domain.ScheduleOn{{Cron: "0 6 * * 1"}} },
		"pull_request": func(o *domain.On) { o.PullRequest = &domain.PullRequestOn{} },
	} {
		s := dispatchSpec(domain.Input{Name: "note", Required: true})
		on(&s.On)
		err := s.Validate()
		if !errors.Is(err, domain.ErrBadTaskSpec) || !strings.Contains(err.Error(), `input "note" is required and has no default`) {
			t.Errorf("%s: err = %v, want a refusal that names the input", name, err)
		}
	}
	s.On.Schedule = []domain.ScheduleOn{{Cron: "0 6 * * 1"}}
	s.On.WorkflowDispatch.Inputs[0].Default = text("the whole site")
	if err := s.Validate(); err != nil {
		t.Errorf("a required input with a default on a schedule: %v", err)
	}
}

func TestEveryStartFillsThePromptWithTheResolvedInputs(t *testing.T) {
	s := dispatchSpec(deployInputs()...)
	s.Prompt = "Deploy ${{ inputs.note }} to ${{ inputs.env }} on ${{ inputs.shards }} shards."
	got, err := s.FillInputs([]byte("{}"), map[string]string{"note": "the cart"})
	if err != nil || got.Prompt != "Deploy the cart to staging on 2 shards." {
		t.Errorf("got %q, %v", got.Prompt, err)
	}
	var bad *domain.InputsError
	if _, err := s.FillInputs([]byte("{}"), nil); !errors.As(err, &bad) {
		t.Errorf("a start without the required note: err = %v, want an InputsError", err)
	}
}

func TestAPullRequestStartFillsThePromptWithTheDefaults(t *testing.T) {
	s := dispatchSpec(domain.Input{Name: "env", Type: domain.InputChoice, Options: []string{"staging", "production"}, Default: text("staging")})
	s.On.PullRequest = &domain.PullRequestOn{}
	s.Prompt = "Check pull request ${{ event.pull_request.number }} on ${{ inputs.env }}."
	got, err := s.FillInputs([]byte(`{"pull_request":{"number":7}}`), nil)
	if err != nil || got.Prompt != "Check pull request 7 on staging." {
		t.Errorf("got %q, %v", got.Prompt, err)
	}
}

func TestTheInputsAStartGaveAreKeptInItsEventContextAndReadBack(t *testing.T) {
	raw, err := domain.WithInputs([]byte(`{"repository":{"full_name":"example-org/shop-web"}}`), map[string]string{"env": "production"})
	if err != nil {
		t.Fatal(err)
	}
	if got := domain.EventInputs(raw); !maps.Equal(got, map[string]string{"env": "production"}) || !strings.Contains(string(raw), "shop-web") {
		t.Errorf("context %s reads back %v", raw, got)
	}
	if raw, err := domain.WithInputs(nil, map[string]string{"env": "qa"}); err != nil || domain.EventInputs(raw)["env"] != "qa" {
		t.Errorf("an event with no context: %s, %v", raw, err)
	}
	if raw, _ := domain.WithInputs([]byte("{}"), nil); string(raw) != "{}" {
		t.Errorf("no inputs changed the context to %s", raw)
	}
}

func TestATaskStartGroupCoversItsInputsAndStaysTheSameWithoutThem(t *testing.T) {
	plain := domain.TaskStartContext{Input: "map the checkout"}
	if plain.Group() != domain.TaskStartGroup("map the checkout") {
		t.Error("a start without inputs changed its group")
	}
	a := domain.TaskStartContext{Input: "map", Inputs: map[string]string{"env": "staging"}}
	b := domain.TaskStartContext{Input: "map", Inputs: map[string]string{"env": "production"}}
	if a.Group() == b.Group() || a.Group() == (domain.TaskStartContext{Input: "map"}).Group() {
		t.Error("starts with other inputs share a group")
	}
	if a.Group() != (domain.TaskStartContext{Input: " map\n", Inputs: map[string]string{"env": "staging"}}).Group() {
		t.Error("the same start written with other spaces has another group")
	}
}
