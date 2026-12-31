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
	key, err := s.mine(ctx, by, ref)
	if err != nil {
		return domain.SettingsVersion{}, err
	}
	return newestLines(ctx, s.db, key)
}

// SaveBoxSpec saves text over version base of the Box's lines. A refused line is an *domain.InvalidSettingsError, a
// stale base a *domain.StaleSettingsError, and a text equal to the newest makes no version.
func (s boxSpecs) SaveBoxSpec(ctx context.Context, by domain.Person, ref string, base int, text string) (domain.SettingsVersion, error) {
	key, err := s.mine(ctx, by, ref)
	if err != nil {
		return domain.SettingsVersion{}, err
	}
	if err := s.check(ctx, text); err != nil {
		return domain.SettingsVersion{}, err
	}
	cur, err := newestLines(ctx, s.db, key)
	if err != nil || text == cur.Text {
		return cur, err
	}
	v, err := s.db.SaveTaskSpec(ctx, domain.TaskSpecWrite{File: domain.BoxSpecFile(key), Base: base, Text: text, By: by, At: systemClock{}.Now()})
	if err == nil && !domain.IsHeldBox(key) {
		err = s.unlessGone(ctx, by, key)
	}
	if errors.Is(err, domain.ErrStaleSettings) {
		newest, err := newestLines(ctx, s.db, key)
		if err != nil {
			return domain.SettingsVersion{}, err
		}
		return domain.SettingsVersion{}, &domain.StaleSettingsError{Newest: newest.N}
	}
	return v, err
}

// mine is the key of the Box ref names while by may change its lines: a held Box by its id or a name by holds, else the
// Box moor made for task <id>, named t<id> as the Boxes list names it.
func (s boxSpecs) mine(ctx context.Context, by domain.Person, ref string) (domain.TaskID, error) {
	b, err := s.boxes.BoxOf(ctx, by, ref)
	id, named := strings.CutPrefix(ref, "t")
	switch {
	case named && id != "" && errors.Is(err, domain.ErrNotFound):
		return s.taskBox(ctx, by, domain.TaskID(id))
	case err != nil:
		return "", err //nolint:wrapcheck // the store names the Box
	case b.State == domain.HeldBoxDeleted:
		return "", fmt.Errorf("box %s: %w", b.Key, domain.ErrNotFound)
	}
	return b.Key, b.Allows(by, domain.ActSpec) //nolint:wrapcheck // its error is the sentence a person reads
}

// taskBox is the key of the Box moor made for task id while its Box proxy is served, for the person who started it. An
// event started the task with nobody behind it, so its Box changes only through its repository's settings.
func (s boxSpecs) taskBox(ctx context.Context, by domain.Person, id domain.TaskID) (domain.TaskID, error) {
	t, err := s.db.Load(ctx, id)
	kept := false
	if err == nil {
		kept, err = keepsSession(ctx, s.db, t)
	}
	switch {
	case err != nil:
		return "", err
	case !kept || t.InBox != "":
		return "", fmt.Errorf("the Box of task %s: %w", id, domain.ErrNotFound)
	case by != t.StartedBy || t.StartedBy.Kind() == domain.PersonEvent:
		return "", fmt.Errorf("%s Box t%s: %w", domain.ActSpec, id, domain.ErrNotBoxOwner)
	}
	return t.ID, nil
}

// unlessGone deletes the lines just saved for a task's Box that went meanwhile, as its removal may have deleted the
// lines before this save wrote them.
func (s boxSpecs) unlessGone(ctx context.Context, by domain.Person, key domain.TaskID) error {
	_, err := s.taskBox(ctx, by, key)
	if errors.Is(err, domain.ErrNotFound) {
		return errors.Join(err, s.db.DeleteBoxSpec(ctx, key))
	}
	return err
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

func lineHolding(text, host string) int {
	for i, l := range strings.Split(text, "\n") {
		if strings.Contains(l, host) {
			return i + 1
		}
	}
	return 0
}

func newestLines(ctx context.Context, db *store.Store, key domain.TaskID) (domain.SettingsVersion, error) {
	v, err := db.LatestTaskSpec(ctx, domain.BoxSpecFile(key))
	if errors.Is(err, domain.ErrNotFound) {
		return domain.SettingsVersion{}, nil
	}
	return v, err //nolint:wrapcheck // the store names the file
}

// ownPolicy is the policy of t's proxy of kind, with on its Box proxy the lines of the Box moor made for t last.
func (a proxyAPI) ownPolicy(ctx context.Context, kind domain.ProxyKind, t domain.Task) (domain.Policy, error) {
	p, err := a.policyOf(ctx, kind, t)
	if err != nil || kind != domain.BoxProxy {
		return p, err
	}
	return a.withBoxLines(ctx, p, t.ID)
}

// withBoxLines is p, whichever layers served it, with the own lines of the Box of key, held or a task's, last.
func (a proxyAPI) withBoxLines(ctx context.Context, p domain.Policy, key domain.TaskID) (domain.Policy, error) {
	v, err := newestLines(ctx, a.db, key)
	if err != nil {
		return domain.Policy{}, err
	}
	spec, err := yamlfile.ParseBoxSpec([]byte(v.Text))
	if err != nil {
		return domain.Policy{}, fmt.Errorf("the lines of Box %s v%d: %w", key, v.N, err)
	}
	org, err := a.svc.Newest(ctx)
	if err != nil {
		return domain.Policy{}, fmt.Errorf("the lines of Box %s: %w", key, err)
	}
	return p.WithBoxHosts(spec, v.N, org), nil
}
