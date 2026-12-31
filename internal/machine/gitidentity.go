package machine

import (
	"cmp"
	"context"
	"strings"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

const noReply = "users.noreply."

// gitIdentity is what a commit of a task started by p carries. login is p's GitHub login when p is a GitHub account that
// signed in here, or the name an OpenID person's sign-in gave, and app the GitHub App's slug, which names moor's bot for
// a task an event started. Anyone else has none.
func gitIdentity(p domain.Person, login, app string) wire.GitIdentity {
	switch p.Kind() {
	case domain.PersonForge:
		host, id, _ := p.Forge()
		if login == "" {
			return wire.GitIdentity{}
		}
		return wire.GitIdentity{Name: login, Email: id + "+" + login + "@" + noReply + host}
	case domain.PersonEvent:
		if app == "" {
			return wire.GitIdentity{}
		}
		return wire.GitIdentity{Name: app + "[bot]", Email: app + "[bot]@" + noReply + "github.com"}
	case domain.PersonService, domain.PersonSeed:
	case domain.PersonNamed:
		if name, _, ok := strings.Cut(string(p), "@"); ok && name != "" && !strings.ContainsAny(string(p), " ,") {
			return wire.GitIdentity{Name: cmp.Or(login, name), Email: string(p)}
		}
	}
	return wire.GitIdentity{}
}

// gitIdentityOf reads what gitIdentity needs of t's starter. A read that fails leaves the task with no identity, as
// tasks had before, and says so.
func (h *holding) gitIdentityOf(ctx context.Context, t domain.Task) *wire.GitIdentity {
	var login, app string
	names := h.c.cfg.Logins
	if t.StartedBy.Kind() == domain.PersonNamed {
		names = h.c.cfg.Names
	}
	if k := t.StartedBy.Kind(); (k == domain.PersonForge || k == domain.PersonNamed) && names != nil {
		logins, err := names(ctx, []domain.Person{t.StartedBy})
		if err != nil {
			h.log.Warn("git identity: name not read", "task", t.ID, "err", err)
		}
		login = logins[t.StartedBy]
	}
	if _, ok := t.StartedBy.Event(); ok && h.c.cfg.AppSlug != nil {
		app = h.c.cfg.AppSlug(ctx)
	}
	if g := gitIdentity(t.StartedBy, login, app); g != (wire.GitIdentity{}) {
		return &g
	}
	return nil
}
