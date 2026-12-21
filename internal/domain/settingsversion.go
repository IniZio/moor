package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrStaleSettings is a settings save whose base is not the newest version, because someone saved first.
var ErrStaleSettings = errors.New("stale settings version")

// SettingsVersion is one saved version of the org settings document. N counts from 1.
type SettingsVersion struct {
	N       int
	Text    string
	Note    string
	SavedBy Person
	SavedAt time.Time
}

// SealedSecret is a credential's secret, encrypted, under its key from SecretKey. KeyID names the key that sealed it.
type SealedSecret struct {
	Key        string
	Ciphertext []byte
	KeyID      string
	UpdatedAt  time.Time
}

// SecretChip is one secret's state, never its value: the secret's name, who stored its value and when, with SetAt zero
// when none is stored. An org secret's name is its key from SecretKey, a repository's is its block's. Needed is true
// when the newest document names it for a rule that gets no value without it.
type SecretChip struct {
	Name   string
	SetBy  Person
	SetAt  time.Time
	Needed bool
	// Hosts are those of the first rule that uses the secret, for the line saying what it is used for.
	Hosts []HostPort
}

func (c SecretChip) Set() bool { return !c.SetAt.IsZero() }

// OrgSecretSet is a person setting, or removing with no Value, the value of the org secret Name, a key from SecretKey.
type OrgSecretSet struct {
	Name  string
	Value string
	By    Person
}

// SettingsWrite is one atomic save: the document as version Base+1, and the secrets a seed document carried.
//
// Base is the version the writer loaded, zero when none exists. The store refuses any other base with
// ErrStaleSettings. A save never drops a stored secret: only a delete of the secret does.
type SettingsWrite struct {
	Base    int
	Text    string
	Note    string
	By      Person
	At      time.Time
	Secrets []SealedSecret
}

// SettingsProblem is one thing wrong in a typed document. Line counts from 1 and is 0 when the problem has no line.
type SettingsProblem struct {
	Line    int
	Message string
	// Near says Line is where a parser noticed the fault, which can be the line before it.
	Near bool
	// Hint explains the form Message's problem broke, or is empty. A view shows it on a second, quieter line.
	Hint string
}

// InvalidSettingsError lists every problem of a refused document.
type InvalidSettingsError struct{ Problems []SettingsProblem }

func (e *InvalidSettingsError) Error() string {
	parts := make([]string, len(e.Problems))
	for i, p := range e.Problems {
		parts[i] = fmt.Sprintf("line %d: %s", p.Line, p.Message)
	}
	return "invalid settings: " + strings.Join(parts, "; ")
}

// StaleSettingsError is a save based on a version that is no longer the newest.
type StaleSettingsError struct{ Newest int }

func (e *StaleSettingsError) Error() string {
	return fmt.Sprintf("settings changed: the newest version is v%d", e.Newest)
}

func (e *StaleSettingsError) Is(target error) bool { return target == ErrStaleSettings }

// SettingsSave is a whole document typed by a person, based on version Base.
type SettingsSave struct {
	Base int
	Text string
	Note string
	By   Person
}

// SettingsSaved is a save's outcome. Unchanged means the document matched the newest version, so no version was made.
// Dropped is the line that says a key the text held is no longer used and was left out, or empty.
type SettingsSaved struct {
	Version   SettingsVersion
	Unchanged bool
	Dropped   string
	// MergedOnto is the newest version the save was merged onto when its base was older, or zero.
	MergedOnto int
}

type DiffKind uint8

const (
	DiffSame DiffKind = iota
	DiffAdded
	DiffRemoved
)

type DiffLine struct {
	Kind DiffKind
	Text string
}

// SettingsEntry is a saved version with its diff against the version before it. Version 1 diffs against nothing.
type SettingsEntry struct {
	SettingsVersion
	Diff []DiffLine
}
