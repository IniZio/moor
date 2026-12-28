package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
)

// heldChange is the change of a held repository's settings from was to now: one part for each key whose value differs,
// in the settings' key order, each the diff of that key's value before and after, both written the one way the settings
// encoder writes them. A key rewritten in another style, or with an order moor never reads moved, shows no line, and an
// item it keeps shows as kept, so the card shows what changes and Apply saves the text whose values it shows.
func heldChange(was, now string) ([]domain.KeyDiff, error) {
	before, errBefore := yamlfile.RepoSpecValues([]byte(was))
	after, errAfter := yamlfile.RepoSpecValues([]byte(now))
	if err := errors.Join(errBefore, errAfter); err != nil {
		return nil, err
	}
	var out []domain.KeyDiff
	for _, k := range domain.RepoSpecKeys() {
		if before[k.Name] != after[k.Name] {
			out = append(out, domain.KeyDiff{Key: k.Name, Diff: settings.Diff(before[k.Name], after[k.Name])})
		}
	}
	return out, nil
}

// diffSides are the texts a whole diff runs from and to.
func diffSides(diff []domain.DiffLine) (was, now string) {
	var before, after strings.Builder
	for _, l := range diff {
		if l.Kind != domain.DiffAdded {
			before.WriteString(l.Text + "\n")
		}
		if l.Kind != domain.DiffRemoved {
			after.WriteString(l.Text + "\n")
		}
	}
	return before.String(), after.String()
}

// changedKeys are the keys a change of a held repository's settings changes, as edits that name each.
func changedKeys(parts []domain.KeyDiff) []domain.SpecEdit {
	out := make([]domain.SpecEdit, len(parts))
	for i, p := range parts {
		out[i] = domain.SpecEdit{Key: p.Key}
	}
	return out
}

// heldParts are the parts of the change from was to now of the settings of repo, held at version base, refused at step
// at when it sets every key to the value it had or changes a key with a door of its own. Propose and Apply both check a
// held change by it, so both refuse alike.
func heldParts(at domain.RefusedAt, repo domain.Repo, base int, was, now string) ([]domain.KeyDiff, error) {
	parts, err := heldChange(was, now)
	switch {
	case err != nil:
		return nil, err
	case len(parts) == 0:
		return nil, fmt.Errorf("%w: the proposed text sets every key to its value in v%d", domain.ErrRefused, base)
	}
	if why := domain.ReachHeld.KeysRefusalAt(at, repo, changedKeys(parts)); why != "" {
		return nil, linkRefused(why)
	}
	return parts, nil
}

// heldEditRefusal refuses text, the change of cur that edits make, as heldParts refuses it at propose, or when it
// changes the value of a key the edits do not name.
func heldEditRefusal(repo domain.Repo, cur domain.SettingsVersion, text string, edits []domain.SpecEdit) error {
	parts, err := heldParts(domain.AtPropose, repo, cur.N, cur.Text, text)
	switch {
	case errors.Is(err, domain.ErrRefused):
		return err
	case err != nil:
		return linkRefused(domain.HeldMore(repo))
	}
	for _, p := range parts {
		if !slices.ContainsFunc(edits, func(e domain.SpecEdit) bool { return e.Key == p.Key }) {
			return linkRefused(domain.HeldMore(repo))
		}
	}
	return nil
}
