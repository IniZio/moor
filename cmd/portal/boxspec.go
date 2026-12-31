package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
)

// boxSpecs keeps each held Box's own lines for its maker, under the organisation's Settings.
type boxSpecs struct {
	boxes interface {
		BoxOf(ctx context.Context, by domain.Person, ref string) (domain.Box, error)
	}
	db  *store.Store
	org *settings.Service
}

// BoxSpec is the newest version of the lines of the Box ref names, version 0 with no text before the first save.
func (s boxSpecs) BoxSpec(ctx context.Context, by domain.Person, ref string) (domain.SettingsVersion, error) {
	b, err := s.mine(ctx, by, ref)
	if err != nil {
		return domain.SettingsVersion{}, err
	}
	return newestLines(ctx, s.db, b.Key)
}

// SaveBoxSpec saves text as the next version of the lines of the Box ref names over version base. A line the parser or
// the organisation's Settings refuse is an *domain.InvalidSettingsError, a base that is not the newest a
// *domain.StaleSettingsError, and a text equal to the newest makes no version.
func (s boxSpecs) SaveBoxSpec(ctx context.Context, by domain.Person, ref string, base int, text string) (domain.SettingsVersion, error) {
	b, err := s.mine(ctx, by, ref)
	if err != nil {
		return domain.SettingsVersion{}, err
	}
	if err := s.check(ctx, text); err != nil {
		return domain.SettingsVersion{}, err
	}
	cur, err := newestLines(ctx, s.db, b.Key)
	if err != nil || text == cur.Text {
		return cur, err
	}
	v, err := s.db.SaveTaskSpec(ctx, domain.TaskSpecWrite{File: domain.BoxSpecFile(b.Key), Base: base, Text: text, By: by, At: systemClock{}.Now()})
	if errors.Is(err, domain.ErrStaleSettings) {
		newest, err := newestLines(ctx, s.db, b.Key)
		if err != nil {
			return domain.SettingsVersion{}, err
		}
		return domain.SettingsVersion{}, &domain.StaleSettingsError{Newest: newest.N}
	}
	return v, err //nolint:wrapcheck // the store names the file
}

// mine is the Box ref names while it lives, refused to anyone but its maker.
func (s boxSpecs) mine(ctx context.Context, by domain.Person, ref string) (domain.Box, error) {
	b, err := s.boxes.BoxOf(ctx, by, ref)
	switch {
	case err != nil:
		return domain.Box{}, err //nolint:wrapcheck // the store names the Box
	case b.State == domain.HeldBoxDeleted:
		return domain.Box{}, fmt.Errorf("box %s: %w", b.Key, domain.ErrNotFound)
	}
	return b, b.Allows(by, domain.ActSpec) //nolint:wrapcheck // its error is the sentence a person reads
}

func (s boxSpecs) check(ctx context.Context, text string) error {
	spec, err := yamlfile.ParseBoxSpec([]byte(text))
	if err != nil {
		return asProblems(err)
	}
	org, err := s.org.Newest(ctx)
	if err != nil {
		return fmt.Errorf("check a Box's lines: %w", err)
	}
	var problems []domain.SettingsProblem
	for _, r := range org.BoxHostRefusals(spec) {
		problems = append(problems, domain.SettingsProblem{Line: lineHolding(text, string(r.Host)), Message: r.Message})
	}
	if len(problems) > 0 {
		return &domain.InvalidSettingsError{Problems: problems}
	}
	return nil
}

// lineHolding is the first line, from 1, that holds host, or 0.
func lineHolding(text, host string) int {
	for i, l := range strings.Split(text, "\n") {
		if strings.Contains(l, host) {
			return i + 1
		}
	}
	return 0
}

// newestLines is the newest version of the Box key's lines, version 0 with no text before the first save.
func newestLines(ctx context.Context, db *store.Store, key domain.TaskID) (domain.SettingsVersion, error) {
	v, err := db.LatestTaskSpec(ctx, domain.BoxSpecFile(key))
	if errors.Is(err, domain.ErrNotFound) {
		return domain.SettingsVersion{}, nil
	}
	return v, err //nolint:wrapcheck // the store names the file
}

// withBoxLines is p, whichever layers served it, with the held Box's own lines last, at their version.
func (a proxyAPI) withBoxLines(ctx context.Context, p domain.Policy, b domain.Box) (domain.Policy, error) {
	v, err := newestLines(ctx, a.db, b.Key)
	if err != nil {
		return domain.Policy{}, err
	}
	spec, err := yamlfile.ParseBoxSpec([]byte(v.Text))
	if err != nil {
		return domain.Policy{}, fmt.Errorf("the lines of Box %s v%d: %w", b.Key, v.N, err)
	}
	org, err := a.svc.Newest(ctx)
	if err != nil {
		return domain.Policy{}, fmt.Errorf("the lines of Box %s: %w", b.Key, err)
	}
	return p.WithBoxHosts(spec, v.N, org), nil
}
