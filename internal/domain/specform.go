package domain

import "fmt"

// SpecForm is the part of a saved task's document that the saved task form shows and edits. Saving the form writes
// these fields onto the document, and every other key and comment stays as typed.
type SpecForm struct {
	Prompt      string
	ByHand      bool
	PullRequest bool
	// Schedule is the one schedule entry, nil for none.
	Schedule     *ScheduleOn
	Repositories []Repo
	// Harness is the agent the saved task runs. Empty leaves the document's own harness as it is, and none is written to a
	// new one, so the settings' default applies.
	Harness string
	// Access is what permissions.forge grants on the repository a task runs on, the "." entry.
	Access []ForgeAction
	// Hosts is permissions.hosts by host, in order. A host the document lists keeps what it allows, and a new one
	// reads only.
	Hosts []HostPort
}

// FormOf is the form of spec, and says why the form cannot show it: more than one schedule, or GitHub access on a
// named repository.
func FormOf(spec TaskSpec) (SpecForm, string) {
	f := SpecForm{
		Prompt: spec.Prompt, ByHand: spec.On.WorkflowDispatch != nil, PullRequest: spec.On.PullRequest != nil,
		Repositories: spec.Repositories,
	}
	if n := len(spec.On.Schedule); n > 1 {
		return f, fmt.Sprintf("It has %d schedules, and the form shows one.", n)
	} else if n == 1 {
		sc := spec.On.Schedule[0]
		f.Schedule = &sc
	}
	for _, g := range spec.Forge {
		if !g.Here {
			return f, "It gives GitHub access on " + string(g.Repo.Path) + ", and the form shows access on the repository a task runs on only."
		}
		if len(g.Pushes) > 0 {
			return f, "It gives push rules in its GitHub access, and the form shows plain access only."
		}
		f.Access = g.Actions
	}
	for _, h := range spec.Hosts {
		f.Hosts = append(f.Hosts, h.Host)
	}
	return f, ""
}
