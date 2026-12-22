package domain_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestANumberInputRefusesNotANumberAndInfinity(t *testing.T) {
	in := []domain.Input{{Name: "shards", Type: domain.InputNumber}}
	for _, v := range []string{"NaN", "nan", "Inf", "-Inf", "+Infinity", "infinity"} {
		_, err := domain.ResolveInputs(in, map[string]string{"shards": v})
		if err == nil || !strings.Contains(err.Error(), "is not a number") {
			t.Errorf("%q: err = %v, want a refusal that it is not a number", v, err)
		}
	}
	for _, v := range []string{"0", "-3", "2.5", "1e3"} {
		if _, err := domain.ResolveInputs(in, map[string]string{"shards": v}); err != nil {
			t.Errorf("%q: %v", v, err)
		}
	}
}

func TestANumberInputCannotHaveADefaultThatIsNotANumber(t *testing.T) {
	err := dispatchSpec(domain.Input{Name: "shards", Type: domain.InputNumber, Default: text("NaN")}).Validate()
	if !errors.Is(err, domain.ErrBadTaskSpec) || !strings.Contains(err.Error(), "not a number") {
		t.Errorf("err = %v, want a bad saved task that says the default is not a number", err)
	}
}

func TestAnInputsRefusalNamesTheInputAtFaultSoAFormCanPutItBesideTheField(t *testing.T) {
	for _, c := range []struct {
		name  string
		given map[string]string
		field string
	}{
		{"missing required", map[string]string{"env": "production"}, "note"},
		{"outside the options", map[string]string{"note": "x", "env": "qa"}, "env"},
		{"not a number", map[string]string{"note": "x", "shards": "two"}, "shards"},
		{"an input the saved task does not declare", map[string]string{"note": "x", "branch": "main"}, ""},
	} {
		_, err := domain.ResolveInputs(deployInputs(), c.given)
		var bad *domain.InputsError
		if !errors.As(err, &bad) || bad.Input != c.field || len(bad.Declared) != len(deployInputs()) {
			t.Errorf("%s: err = %v, want an InputsError at %q that carries the declared inputs", c.name, err, c.field)
		}
	}
}

func TestInputsAreTheOnesTheSavedTaskDeclaresInOrderAndNoneWhenItDeclaresNone(t *testing.T) {
	if got := dispatchSpec(deployInputs()...).DispatchInputs(); len(got) != 4 || got[0].Name != "env" || got[3].Name != "shards" {
		t.Errorf("DispatchInputs = %v, want the four in declared order", got)
	}
	if got := (domain.TaskSpec{}).DispatchInputs(); len(got) != 0 {
		t.Errorf("a saved task with no dispatch event: DispatchInputs = %v, want none", got)
	}
}

func TestStartingWithInputsOnAJSONNullContextKeepsThemAndDoesNotPanic(t *testing.T) {
	for _, context := range []string{"null", "", "{}"} {
		raw, err := domain.WithInputs([]byte(context), map[string]string{"env": "production"})
		if err != nil {
			t.Errorf("context %q: %v", context, err)
			continue
		}
		if got := domain.EventInputs(raw); got["env"] != "production" {
			t.Errorf("context %q: inputs %v in %s, want env=production", context, got, raw)
		}
	}
}
