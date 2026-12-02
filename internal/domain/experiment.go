package domain

import (
	"fmt"
	"hash/fnv"
)

// Experiment is an A/B test from the settings: each new task that leaves Field to the settings runs one of the arms,
// picked by weight from the task's id, and its lock records the arm by the experiment's name.
type Experiment struct {
	Name  string
	Field string
	Arms  []Arm
}

// Arm is a value the field takes and its share of the tasks.
type Arm struct {
	Value  string
	Weight int
}

// FieldHarness is the one field an experiment sets so far: the launcher.
const FieldHarness = "harness"

// ArmOf is the arm the task with id runs. The same name and id give the same arm on every portal.
func (e Experiment) ArmOf(id TaskID) string {
	total := 0
	for _, a := range e.Arms {
		total += a.Weight
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(e.Name + "/" + string(id)))
	n := int(h.Sum64() % uint64(total))
	for _, a := range e.Arms {
		if n < a.Weight {
			return a.Value
		}
		n -= a.Weight
	}
	return e.Arms[len(e.Arms)-1].Value
}

func (e Experiment) validate() error {
	if _, err := ParseName(e.Name); err != nil {
		return err
	}
	if e.Field != FieldHarness {
		return fmt.Errorf("%w: experiment %q sets %q; the field it sets can be harness", ErrBadSettings, e.Name, e.Field)
	}
	seen := map[string]bool{}
	for _, a := range e.Arms {
		if _, err := ParseHarness(a.Value); err != nil || seen[a.Value] || a.Weight < 1 || a.Weight > 100 {
			return fmt.Errorf("%w: experiment %q: arm %q needs a launcher name, once, with a weight of 1 to 100", ErrBadSettings, e.Name, a.Value)
		}
		seen[a.Value] = true
	}
	if len(e.Arms) < 2 {
		return fmt.Errorf("%w: experiment %q needs two arms or more", ErrBadSettings, e.Name)
	}
	return nil
}

func validExperiments(list []Experiment) error {
	fields := map[string]string{}
	for _, e := range list {
		if err := e.validate(); err != nil {
			return err
		}
		if other, ok := fields[e.Field]; ok {
			return fmt.Errorf("%w: experiments %q and %q both set %s", ErrBadSettings, other, e.Name, e.Field)
		}
		fields[e.Field] = e.Name
	}
	return nil
}

// Harnesses picks the launcher of a new task by its id, with the experiment arms that chose it.
type Harnesses func(TaskID) (string, map[string]string)

// HarnessFor is the launcher a new task with id runs when it names none, and the experiment arm that chose it, if any.
// An empty id, as for a task a Try measures, takes part in no experiment.
func (s Settings) HarnessFor(id TaskID) (string, map[string]string) {
	for _, e := range s.Experiments {
		if e.Field == FieldHarness && id != "" {
			arm := e.ArmOf(id)
			return arm, map[string]string{e.Name: arm}
		}
	}
	if s.Harness != "" {
		return s.Harness, nil
	}
	return DefaultHarness, nil
}
