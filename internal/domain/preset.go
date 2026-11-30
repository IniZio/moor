package domain

import (
	"fmt"
	"slices"
	"strings"
)

// HostGroup names one group of the host preset, such as npm or debian.
type HostGroup string

// presetRow is hosts of one group. A row with no paths lets every request through, so the proxy tunnels its hosts
// untouched; a row with paths lets GET and HEAD read only those, which the proxy must intercept to judge.
type presetRow struct {
	group string
	hosts []string
	paths []string
}

// presetRulePrefix starts the name of each rule the preset adds.
const presetRulePrefix = "preset-"

// PresetGroups are the groups of the host preset, in table order.
func PresetGroups() []HostGroup {
	var out []HostGroup
	for _, row := range presetTable {
		if g := HostGroup(row.group); !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	return out
}

// HostGroups is the groups a task's Box may read the hosts of: the document's list, which may be empty, or every
// group when the document has no preset_hosts key.
func (s Settings) HostGroups() []HostGroup {
	if s.PresetHosts == nil {
		return PresetGroups()
	}
	return slices.Clone(s.PresetHosts)
}

// ParseHostGroup checks a preset_hosts item, and names the groups it could have been.
func ParseHostGroup(s string) (HostGroup, error) {
	g := HostGroup(s)
	if !slices.Contains(PresetGroups(), g) {
		var names []string
		for _, p := range PresetGroups() {
			names = append(names, string(p))
		}
		return "", fmt.Errorf("%w: preset host group %q is not one of %s", ErrBadSettings, s, strings.Join(names, ", "))
	}
	return g, nil
}

func (s Settings) validLists() error {
	if err := s.validProtected(); err != nil {
		return err
	}
	return s.validPreset()
}

func (s Settings) validPreset() error {
	for i, g := range s.PresetHosts {
		if _, err := ParseHostGroup(string(g)); err != nil {
			return err
		}
		if slices.Contains(s.PresetHosts[:i], g) {
			return fmt.Errorf("%w: preset host group %q is listed twice", ErrBadSettings, g)
		}
	}
	return nil
}

// WithPreset adds the rules of the preset groups the policy names, after its own rules, for the hosts that no
// rule of its own lets every request through. A request both pass takes the policy's own rule, with its credential, and
// its ask entries hold it. The result names no groups, so adding them twice adds nothing.
func (p Policy) WithPreset() Policy {
	own := p.Rules
	p.Rules = slices.Clone(own)
	for _, row := range presetTable {
		if !slices.Contains(p.Presets, HostGroup(row.group)) {
			continue
		}
		if r, ok := row.rule(own); ok {
			p.Rules = append(p.Rules, r)
		}
	}
	p.Presets = nil
	return p
}

func (row presetRow) rule(own []Rule) (Rule, bool) {
	r := Rule{Name: presetRulePrefix + row.group}
	for _, text := range row.hosts {
		hp, err := ParseHostPort(text)
		if err == nil && !openTo(own, hp) {
			r.Hosts = append(r.Hosts, hp)
		}
	}
	r.Allow.Any = len(row.paths) == 0
	for _, path := range row.paths {
		if e, err := ParseEntry("GET|HEAD " + path); err == nil {
			r.Allow.Entries = append(r.Allow.Entries, e)
		}
	}
	return r, len(r.Hosts) > 0 && (r.Allow.Any || len(r.Allow.Entries) > 0)
}

// openTo is true when a rule lets every request to the host through and holds none, so a preset rule on it adds nothing.
func openTo(rules []Rule, hp HostPort) bool {
	return slices.ContainsFunc(rules, func(r Rule) bool {
		return r.Allow.Any && len(r.Ask) == 0 && slices.ContainsFunc(r.Hosts, func(h HostPort) bool { return h.Port == hp.Port && h.Host.Covers(hp.Host) })
	})
}
