package domain

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
)

// InputType is the type of a run input, with GitHub Actions' names. Empty reads as InputString.
type InputType string

const (
	InputString  InputType = "string"
	InputChoice  InputType = "choice"
	InputBoolean InputType = "boolean"
	InputNumber  InputType = "number"
)

var inputTypes = []InputType{InputString, InputChoice, InputBoolean, InputNumber}

func (in Input) kind() InputType { return cmp.Or(in.Type, InputString) }

// Check refuses an input no start could give a value of its type: an unknown type, a choice with no options, and a
// default its type does not allow.
func (in Input) Check() error {
	switch {
	case !slices.Contains(inputTypes, in.kind()):
		return fmt.Errorf("input %q has type %q, and the types are string, choice, boolean and number", in.Name, in.Type)
	case in.kind() == InputChoice && len(in.Options) == 0:
		return fmt.Errorf("input %q is a choice with no options", in.Name)
	case in.Default != nil && in.refuses(*in.Default) != "":
		return fmt.Errorf("input %q: default %s", in.Name, in.refuses(*in.Default))
	}
	return nil
}

// refuses says why v is no value of the input, and is empty when it is one.
func (in Input) refuses(v string) string {
	switch in.kind() {
	case InputChoice:
		if !slices.Contains(in.Options, v) {
			return fmt.Sprintf("%q is not one of %s", v, quoteAll(in.Options))
		}
	case InputBoolean:
		if v != "true" && v != "false" {
			return fmt.Sprintf("%q is not true or false", v)
		}
	case InputNumber:
		if n, err := strconv.ParseFloat(v, 64); err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return fmt.Sprintf("%q is not a number", v)
		}
	case InputString:
	}
	return ""
}

func quoteAll(list []string) string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = strconv.Quote(s)
	}
	return strings.Join(out, ", ")
}

// describe words the input as a start needs it, such as "env (choice of staging, production; default staging)".
func (in Input) describe() string {
	what := string(in.kind())
	if in.kind() == InputChoice {
		what += " of " + strings.Join(in.Options, ", ")
	}
	if in.Required {
		what += ", required"
	}
	if in.Default != nil {
		what += "; default " + *in.Default
	}
	return in.Name + " (" + what + ")"
}

// InputsError is a start refused for its inputs. Why names the input at fault and what it allows, Input is the name of
// that input, empty when no one declared input is at fault, and Declared is every input the saved task declares, so the
// one who started it can correct the start.
type InputsError struct {
	Why      string
	Input    string
	Declared []Input
}

func (e *InputsError) Error() string {
	if len(e.Declared) == 0 {
		return e.Why + ". The saved task declares no inputs"
	}
	words := make([]string, len(e.Declared))
	for i, in := range e.Declared {
		words[i] = in.describe()
	}
	return e.Why + ". The saved task's inputs: " + strings.Join(words, ", ")
}

// ResolveInputs is the value of each declared input for a start that gave given: the given value, else its default,
// else empty text, as GitHub Actions gives. It refuses a name the saved task does not declare, a required input with
// neither a value nor a default, and a value its type does not allow, with an *InputsError.
func ResolveInputs(declared []Input, given map[string]string) (map[string]string, error) {
	fail := func(input, format string, args ...any) error {
		return &InputsError{Why: fmt.Sprintf(format, args...), Input: input, Declared: declared}
	}
	for _, name := range slices.Sorted(maps.Keys(given)) {
		if !slices.ContainsFunc(declared, func(in Input) bool { return in.Name == name }) {
			return nil, fail("", "there is no input %q", name)
		}
	}
	values := make(map[string]string, len(declared))
	for _, in := range declared {
		v, ok := given[in.Name]
		switch {
		case ok && in.refuses(v) != "":
			return nil, fail(in.Name, "input %q: %s", in.Name, in.refuses(v))
		case ok:
		case in.Default != nil:
			v = *in.Default
		case in.Required:
			return nil, fail(in.Name, "input %q is required", in.Name)
		}
		values[in.Name] = v
	}
	return values, nil
}

// FillInputs fills both prompts from the event's raw JSON payload and the inputs a start gave, each declared input
// resolved by ResolveInputs.
func (s TaskSpec) FillInputs(payload json.RawMessage, given map[string]string) (Prompts, error) {
	values, err := ResolveInputs(s.DispatchInputs(), given)
	if err != nil {
		return Prompts{}, err
	}
	return s.Fill(payload, values)
}

// DispatchInputs are the inputs the saved task declares, in the order it declares them, none when it declares none.
func (s TaskSpec) DispatchInputs() []Input {
	if d := s.On.WorkflowDispatch; d != nil {
		return d.Inputs
	}
	return nil
}

// unattended refuses a required input with no default on a saved task that a schedule or a pull request starts, since
// those starts give no inputs and so could never start it.
func (o On) unattended() error {
	if o.WorkflowDispatch == nil || (o.PullRequest == nil && len(o.Schedule) == 0) {
		return nil
	}
	for _, in := range o.WorkflowDispatch.Inputs {
		if in.Required && in.Default == nil {
			return fmt.Errorf("input %q is required and has no default, so a schedule or a pull request could never start "+
				"this saved task: give it a default, or leave out schedule and pull_request so it starts only by hand or from a task", in.Name)
		}
	}
	return nil
}

// eventInputs is the part of an event context that keeps the inputs a start gave, where GitHub's workflow_dispatch
// event keeps them and where TaskStartContext does.
type eventInputs struct {
	Inputs map[string]string `json:"inputs"`
}

// EventInputs reads the inputs a start gave from its event context, none when it gave none.
func EventInputs(context json.RawMessage) map[string]string {
	var c eventInputs
	if json.Unmarshal(context, &c) != nil {
		return nil
	}
	return c.Inputs
}

// WithInputs is the event context, a JSON object or none, with the inputs a start gave under "inputs". No inputs leave
// it as it is.
func WithInputs(context json.RawMessage, inputs map[string]string) (json.RawMessage, error) {
	if len(inputs) == 0 {
		return context, nil
	}
	doc := map[string]json.RawMessage{}
	if len(context) > 0 {
		if err := json.Unmarshal(context, &doc); err != nil {
			return nil, fmt.Errorf("the event context is not a JSON object: %w", err)
		}
	}
	if doc == nil { // a JSON null leaves the map nil
		doc = map[string]json.RawMessage{}
	}
	raw, err := json.Marshal(inputs)
	if err != nil {
		return nil, fmt.Errorf("encode the inputs: %w", err)
	}
	doc["inputs"] = raw
	out, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("encode the event context: %w", err)
	}
	return out, nil
}
