package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
	"github.com/IniZio/moor/internal/web"
)

// boxSpecs keeps each held Box's own lines for its maker, under the organisation's Settings.
type boxSpecs struct {
	boxes interface {
		BoxOf(ctx context.Context, by domain.Person, ref string) (domain.Box, error)
	}
	db    *store.Store
	org   *settings.Service
	reach boxReach
}

// boxReach bounds a Box's GitHub grants: the App's repositories and what the maker sees, all with no GitHub sign-in.
type boxReach struct {
	installed func(context.Context) ([]domain.Repo, error)
	sights    web.Sights
}

func (r boxReach) of(ctx context.Context, maker domain.Person) ([]domain.Repo, domain.Sight, error) {
	var installed []domain.Repo
	var sight domain.Sight
	var err error
	if r.installed != nil {
		installed, err = r.installed(ctx)
	}
	if err == nil && r.sights != nil {
		sight, err = r.sights.SightOf(ctx, maker)
	}
	if err != nil {
		return nil, domain.Sight{}, fmt.Errorf("the reach of the GitHub grants of a Box's lines: %w", err)
	}
	return installed, sight, nil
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
	return s.saveLines(ctx, by, key, base, text, "", domain.BoxGrantRefusal)
}

// grantCheck refuses a grant of a Box's lines: domain.BoxGrantRefusal where a person saves or applies it, and
// domain.BoxGrantRefusalOnLastReach where the Box's maker may be away.
type grantCheck func(g domain.ForgeGrant, own domain.Repo, installed []domain.Repo, maker domain.Sight) string

//nolint:revive // each caller names who saves, over which version, what, why, and which check of a grant its save needs
func (s boxSpecs) saveLines(ctx context.Context, by domain.Person, key domain.TaskID, base int, text, note string, grants grantCheck) (domain.SettingsVersion, error) {
	if err := s.check(ctx, key, text, grants); err != nil {
		return domain.SettingsVersion{}, err
	}
	cur, err := newestLines(ctx, s.db, key)
	if err != nil || text == cur.Text {
		return cur, err
	}
	v, err := s.db.SaveTaskSpec(ctx, domain.TaskSpecWrite{File: domain.BoxSpecFile(key), Base: base, Text: text, Note: note, By: by, At: systemClock{}.Now()})
	if err == nil && !domain.IsHeldBox(key) {
		err = s.unlessGone(ctx, key)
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

// makerOf refuses by unless by may change the lines of the Box of key, by the rule mine has for a Box a person names.
func (s boxSpecs) makerOf(ctx context.Context, by domain.Person, key domain.TaskID) error {
	if !domain.IsHeldBox(key) {
		_, err := s.taskBox(ctx, by, key)
		return err
	}
	b, err := s.db.BoxByKey(ctx, key)
	switch {
	case err != nil:
		return err //nolint:wrapcheck // the store names the Box
	case b.State == domain.HeldBoxDeleted:
		return fmt.Errorf("box %s: %w", b.Key, domain.ErrNotFound)
	}
	return b.Allows(by, domain.ActSpec) //nolint:wrapcheck // its error is the sentence a person reads
}

// MakesBox tells whether by, signed in as themselves, may change the lines of the Box of key.
func (s boxSpecs) MakesBox(ctx context.Context, by domain.Person, key domain.TaskID) bool {
	return by.Decides() && s.makerOf(ctx, by, key) == nil
}

// BoxBlocked lists for its maker the requests the proxy of the Box ref names refused while no task worked in it.
func (s boxSpecs) BoxBlocked(ctx context.Context, by domain.Person, ref string) ([]domain.BlockedRequest, error) {
	key, err := s.mine(ctx, by, ref)
	if err != nil {
		return nil, err
	}
	return s.db.BlockedRequests(ctx, key) //nolint:wrapcheck // the store names the Box
}

// AllowBox writes the lines of the refused requests ids, all of one Box, into that Box's lines as one version over the
// newest, and decides them allowed for it. Only the Box's maker, signed in as themselves, writes them.
func (s boxSpecs) AllowBox(ctx context.Context, ids []domain.BlockedID, by domain.Person) (domain.BoxAllow, error) {
	rows, key, err := s.boxRows(ctx, ids)
	switch {
	case err != nil:
		return domain.BoxAllow{}, err
	case !by.Decides():
		return domain.BoxAllow{}, fmt.Errorf("%w: a person adds the line to a Box's lines from here, not the task's agent, its terminal or a service token: sign in as yourself", domain.ErrRefused)
	}
	if err := s.makerOf(ctx, by, key); err != nil {
		return domain.BoxAllow{}, err
	}
	cur, err := newestLines(ctx, s.db, key)
	if err != nil {
		return domain.BoxAllow{}, err
	}
	text := []byte(cur.Text)
	for _, b := range rows {
		line, _ := b.BoxLine()
		if text, err = yamlfile.AllowBoxHost(text, line); err != nil {
			return domain.BoxAllow{}, fmt.Errorf("allow %s in the lines of Box %s: %w", b.Request(), key, asProblems(err))
		}
	}
	v, err := s.saveLines(ctx, by, key, cur.N, string(text), "", domain.BoxGrantRefusal)
	var invalid *domain.InvalidSettingsError
	switch {
	case errors.As(err, &invalid):
		return domain.BoxAllow{}, fmt.Errorf("%w: %s", domain.ErrRefused, problemsLine(invalid.Problems))
	case err != nil:
		return domain.BoxAllow{}, err
	}
	if err := s.db.DecideBlocked(ctx, ids, domain.AllowedBox, string(by), time.Now()); err != nil {
		return domain.BoxAllow{}, fmt.Errorf("decide blocked requests %v: %w", ids, err)
	}
	line, _ := rows[0].BoxLine()
	return domain.BoxAllow{Box: key, Line: line, Version: v.N}, nil
}

// boxRows is the rows of ids and the key of the Box they were refused in: the held Box a row names when no task worked
// in it, else its task's. Each is a refused host or request a line can say.
func (s boxSpecs) boxRows(ctx context.Context, ids []domain.BlockedID) ([]domain.BlockedRequest, domain.TaskID, error) {
	var rows []domain.BlockedRequest
	var key domain.TaskID
	for _, id := range ids {
		b, in, err := s.boxRow(ctx, id)
		if err != nil {
			return nil, "", err
		}
		if _, ok := b.BoxLine(); !ok || !b.Allowable() || b.Reason == domain.DenyAsk || key != "" && in != key {
			return nil, "", fmt.Errorf("%w: %s cannot be allowed in the lines of Box %s", domain.ErrRefused, b.Request(), in)
		}
		key, rows = in, append(rows, b)
	}
	if len(rows) == 0 {
		return nil, "", fmt.Errorf("allow in a Box's lines: no request: %w", domain.ErrNotFound)
	}
	return rows, key, nil
}

func (s boxSpecs) boxRow(ctx context.Context, id domain.BlockedID) (domain.BlockedRequest, domain.TaskID, error) {
	b, err := s.db.BlockedRequest(ctx, id)
	if err != nil {
		return b, "", fmt.Errorf("blocked request %d: %w", id, err)
	}
	if domain.IsHeldBox(b.Task) {
		return b, b.Task, nil
	}
	t, err := s.db.Load(ctx, b.Task)
	if err != nil {
		return b, "", fmt.Errorf("task %s: %w", b.Task, err)
	}
	return b, t.BoxKey(), nil
}

// taskBox is the key of the Box moor made for task id while its Box proxy is served, for the person who started it. An
// event started the task with nobody behind it, so its Box changes only through its repository's settings.
func (s boxSpecs) taskBox(ctx context.Context, by domain.Person, id domain.TaskID) (domain.TaskID, error) {
	t, err := s.liveBox(ctx, id)
	switch {
	case err != nil:
		return "", err
	case by != t.StartedBy || t.StartedBy.Kind() == domain.PersonEvent:
		return "", fmt.Errorf("%s Box t%s: %w", domain.ActSpec, id, domain.ErrNotBoxOwner)
	}
	return t.ID, nil
}

// liveBox is task id while the Box moor made for it is served.
func (s boxSpecs) liveBox(ctx context.Context, id domain.TaskID) (domain.Task, error) {
	t, err := s.db.Load(ctx, id)
	kept := false
	if err == nil {
		kept, err = keepsSession(ctx, s.db, t)
	}
	switch {
	case err != nil:
		return t, err
	case !kept || t.InBox != "":
		return t, fmt.Errorf("the Box of task %s: %w", id, domain.ErrNotFound)
	}
	return t, nil
}

// unlessGone deletes the lines just saved for a task's Box that went meanwhile, as its removal may have deleted the
// lines before this save wrote them.
func (s boxSpecs) unlessGone(ctx context.Context, key domain.TaskID) error {
	_, err := s.liveBox(ctx, key)
	if errors.Is(err, domain.ErrNotFound) {
		return errors.Join(err, s.db.DeleteBoxSpec(ctx, key))
	}
	return err
}

// madeBy is who made the Box of key and the repository it was made for, none for a held Box made for none.
func (s boxSpecs) madeBy(ctx context.Context, key domain.TaskID) (domain.Person, domain.Repo, error) {
	if domain.IsHeldBox(key) {
		b, err := s.db.BoxByKey(ctx, key)
		return b.Owner, b.Repo, err //nolint:wrapcheck // the store names the Box
	}
	t, err := s.db.Load(ctx, key)
	return t.StartedBy, t.Repo, err //nolint:wrapcheck // the store names the task
}

func (s boxSpecs) check(ctx context.Context, key domain.TaskID, text string, grants grantCheck) error {
	spec, err := yamlfile.ParseBoxSpec([]byte(text))
	if err != nil {
		var lines yamlfile.ParseErrors
		if errors.As(err, &lines) && slices.ContainsFunc(lines, func(l yamlfile.ParseError) bool { return !l.Refused }) {
			return unreadLines{asProblems(err)}
		}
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
	if len(spec.Forge) > 0 {
		refused, err := s.grantRefusals(ctx, key, text, spec, grants)
		if err != nil {
			return err
		}
		problems = append(problems, refused...)
	}
	if len(problems) > 0 {
		return &domain.InvalidSettingsError{Problems: problems}
	}
	return nil
}

// unreadLines marks a refusal of lines that do not read as Box lines at all, as against one past the ceiling, so an
// agent that proposed them is shown what lines look like.
type unreadLines struct{ error }

func (u unreadLines) Unwrap() error { return u.error }

// grantRefusals are the grants of spec past the reach of the Box's maker, each on the line of its repository.
func (s boxSpecs) grantRefusals(ctx context.Context, key domain.TaskID, text string, spec domain.BoxSpec, grants grantCheck) ([]domain.SettingsProblem, error) {
	maker, own, err := s.madeBy(ctx, key)
	if err != nil {
		return nil, err
	}
	installed, sight, err := s.reach.of(ctx, maker)
	if err != nil {
		return nil, err
	}
	var out []domain.SettingsProblem
	for _, g := range spec.Forge {
		if why := grants(g, own, installed, sight); why != "" {
			line := lineHolding(text, string(g.Repo.Path)+":")
			if g.Here {
				line = max(lineHolding(text, "\".\":"), lineHolding(text, "'.':"))
			}
			out = append(out, domain.SettingsProblem{Line: line, Message: why})
		}
	}
	return out, nil
}

func lineHolding(text, host string) int {
	for i, l := range strings.Split(text, "\n") {
		if strings.Contains(l, host) {
			return i + 1
		}
	}
	return 0
}

// BoxHosts is the hosts of the Box of key's saved lines that stand under the organisation's settings, for its page.
func (s boxSpecs) BoxHosts(ctx context.Context, key domain.TaskID) ([]domain.HostAllow, error) {
	v, err := newestLines(ctx, s.db, key)
	if err != nil {
		return nil, err
	}
	spec, err := yamlfile.ParseBoxSpec([]byte(v.Text))
	if err != nil {
		return nil, fmt.Errorf("the lines of Box %s v%d: %w", key, v.N, err)
	}
	org, err := s.org.Newest(ctx)
	if err != nil {
		return nil, fmt.Errorf("the lines of Box %s: %w", key, err)
	}
	return spec.StandingHosts(org), nil
}

func newestLines(ctx context.Context, db *store.Store, key domain.TaskID) (domain.SettingsVersion, error) {
	v, err := db.LatestTaskSpec(ctx, domain.BoxSpecFile(key))
	if errors.Is(err, domain.ErrNotFound) {
		return domain.SettingsVersion{}, nil
	}
	return v, err //nolint:wrapcheck // the store names the file
}

// withBoxGrants is t holding the grants that stand of the lines of the Box of key, made by maker for own; none when GitHub fails.
func (a proxyAPI) withBoxGrants(ctx context.Context, key domain.TaskID, maker domain.Person, own domain.Repo, t domain.Task) (domain.Task, error) {
	v, err := newestLines(ctx, a.db, key)
	if err != nil {
		return t, err
	}
	spec, err := yamlfile.ParseBoxSpec([]byte(v.Text))
	if err != nil || len(spec.Forge) == 0 {
		return t, err //nolint:wrapcheck // withBoxLines names the lines that do not read
	}
	installed, sight, err := a.reach.of(ctx, maker)
	if err != nil {
		a.log.Warn("the GitHub grants of a Box's lines are dropped", "box", key, "err", err)
		return t, nil
	}
	return t.WithGrants(spec.Grants(own, installed, sight)) //nolint:wrapcheck // only a grant the parser refuses fails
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
