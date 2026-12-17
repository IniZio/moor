package domain

import (
	"errors"
	"slices"
	"time"
)

// harnessHosts is the model API host each harness launcher in images/desk/harness.d calls. A launcher not listed here
// calls no model host, so it needs no key.
var harnessHosts = map[string]string{
	"claude": "api.anthropic.com",
	"grok":   "api2.cursor.sh",
}

// ErrNotAgentKey is a connection no model rule of the newest team settings names, which nobody may hold as their own.
var ErrNotAgentKey = errors.New("not an agent key")

// AgentKey is a connection that the credential of a model rule names: one each person holds their own value of.
// Hosts are the rule's hosts, and Harnesses the launchers that call one of them, by name.
type AgentKey struct {
	Connection string
	Hosts      []HostPort
	Harnesses  []string
}

// OwnKey is an agent key with the state of one person's value, never the value: stored when UpdatedAt is set.
type OwnKey struct {
	AgentKey
	UpdatedAt time.Time
}

func (k OwnKey) Stored() bool { return !k.UpdatedAt.IsZero() }

// OwnKeySet is a person's value for one of their agent keys.
type OwnKeySet struct {
	Person     Person
	Connection string
	Value      string
}

// HarnessKey is the connection the harness needs under the settings: the credential of the model rule that covers the
// host the harness calls. False when the harness calls no model host or no model rule covers it, and no key is needed.
func (s Settings) HarnessKey(harness string) (string, bool) {
	host, ok := harnessHosts[harness]
	if !ok {
		return "", false
	}
	for _, r := range s.Rules {
		if r.Model() && r.Credential != "" && r.Covers(host, DefaultPort) {
			return r.Credential, true
		}
	}
	return "", false
}

// AgentKeys are the connections the model rules name, once each in the rules' order.
func (s Settings) AgentKeys() []AgentKey {
	var out []AgentKey
	for _, r := range s.Rules {
		if !r.Model() || r.Credential == "" || slices.ContainsFunc(out, func(k AgentKey) bool { return k.Connection == r.Credential }) {
			continue
		}
		out = append(out, AgentKey{Connection: r.Credential, Hosts: r.Hosts, Harnesses: s.harnessesOf(r.Credential)})
	}
	return out
}

// harnessesOf are the launchers that need the connection, by name.
func (s Settings) harnessesOf(connection string) []string {
	var out []string
	for h := range harnessHosts {
		if c, ok := s.HarnessKey(h); ok && c == connection {
			out = append(out, h)
		}
	}
	slices.Sort(out)
	return out
}

// AgentKey is the agent key named connection, false when no model rule names it.
func (s Settings) AgentKey(connection string) (AgentKey, bool) {
	keys := s.AgentKeys()
	i := slices.IndexFunc(keys, func(k AgentKey) bool { return k.Connection == connection })
	if i < 0 {
		return AgentKey{}, false
	}
	return keys[i], true
}
