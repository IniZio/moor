package domain

import "slices"

// NetworkForm is the part of the settings document the Network tab edits. Saving it writes these fields onto the
// document, and every other key, rule and comment stays as typed.
type NetworkForm struct {
	// Branches is protected_branches as listed. Onto a document with no such key, the preset writes nothing.
	Branches []BranchPattern
	Preset   PresetChoice
	// Remove names the rules dropped whole. A rule it does not name stays as typed.
	Remove []string
	// Add is a rule for a new host, nil for none.
	Add *HostRule
}

// PresetChoice is what the form sets preset_hosts to.
type PresetChoice uint8

const (
	// PresetKeep leaves preset_hosts as it is, a list of groups the form shows but does not change.
	PresetKeep PresetChoice = iota
	// PresetAll drops the key, which means every group.
	PresetAll
	// PresetNone writes an empty list.
	PresetNone
)

// HostRule is a rule the Network tab writes: a host, the connection whose key it sends as BearerInject, empty for
// none, and the methods it allows on every path, none for every method.
type HostRule struct {
	Host       HostPort
	Credential string
	Methods    []Method
}

// BearerInject is how a rule the Network tab writes sends its connection's key.
var BearerInject = HeaderInject{Name: "Authorization", Form: "Bearer {secret}"}

// AnyPath is the path of an entry that allows its methods everywhere.
const AnyPath = "/**"

// IsRow says whether the Network tab can show r as a row it may remove: its hosts, a connection sent as BearerInject,
// and methods allowed on every path. Any other rule is changed in the YAML view.
func (r Rule) IsRow() bool {
	if len(r.Ask) > 0 || len(r.BoxEnv) > 0 || len(r.GraphQLMutations) > 0 {
		return false
	}
	if r.Credential != "" && r.Inject != Inject(BearerInject) {
		return false
	}
	return !slices.ContainsFunc(r.Allow.Entries, func(e Entry) bool { return e.Path != AnyPath })
}

// Methods are the methods a allows, each once in the order its entries name them, and none when it allows any request.
func (a Access) Methods() []Method {
	var out []Method
	for _, e := range a.Entries {
		for _, m := range e.Methods {
			if !slices.Contains(out, m) {
				out = append(out, m)
			}
		}
	}
	return out
}
