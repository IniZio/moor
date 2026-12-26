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

// KeyHolder is the person whose own agent key the task's model calls use: the one who started it by hand, with a prompt,
// Run, Re-run, Retry or Try. Whoever steers it later, it stays the starter. False for a task an event, a schedule or
// automation started, and for a Prepare task, which use the team's key.
func (t Task) KeyHolder() (Person, bool) {
	if t.Prepare != nil || !t.StartedBy.Decides() {
		return "", false
	}
	return t.StartedBy, true
}

// MissingKeyError refuses a start by hand on an agent that needs an agent key the person has stored no value of.
type MissingKeyError struct{ Agent, Key string }

func (e *MissingKeyError) Error() string { return "Not started: " + e.Need() + "." }

// Need says what the agent lacks, "grok needs your own key" when the key has the agent's name.
func (e *MissingKeyError) Need() string {
	if e.Agent == e.Key {
		return e.Agent + " needs your own key"
	}
	return e.Agent + " needs your own " + e.Key + " key"
}

// KeyGoneError refuses to start an ended task again when Holder, whose own agent key it runs on, has no value of
// that key now.
type KeyGoneError struct{ Holder Person }

func (e *KeyGoneError) Error() string {
	return string(e.Holder) + " has no agent key now"
}

// NoOwnKey is the reason a proxy gives for a task started by hand whose starter has no value of the agent key.
func NoOwnKey(connection string) string {
	return "the person who started this task has no " + connection + " key of their own; they set it in Settings, Your keys"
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
