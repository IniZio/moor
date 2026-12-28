package web

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"unicode"

	"github.com/IniZio/moor/internal/domain"
)

type personKey struct{}

const maxPersonLen = 200

func personOf(ctx context.Context) domain.Person {
	p, _ := ctx.Value(personKey{}).(domain.Person)
	return p
}

// People reads the logins of forge accounts that signed in here.
type People interface {
	Logins(ctx context.Context, keys []domain.Person) (map[domain.Person]string, error)
	// ByLogin reads the accounts that signed in here by their logins, which it matches ignoring case.
	ByLogin(ctx context.Context, logins []string) (map[string]domain.Person, error)
}

// names shows people on screens: a forge account by its login, a service by its name, an event by eventName, anyone
// else as stored.
type personNames map[domain.Person]string

// eventNames are the words for the event persons that "<source> event" would misname.
var eventNames = map[domain.EventSource]string{domain.SetupSource: "Prepare"}

// eventName is the one name a page gives the event person of source.
func eventName(source domain.EventSource) string {
	if name, ok := eventNames[source]; ok {
		return name
	}
	return string(source) + " event"
}

func (n personNames) of(p domain.Person) string {
	if login, ok := n[p]; ok {
		return login
	}
	if svc, ok := p.Service(); ok {
		return svc
	}
	if source, ok := p.Event(); ok {
		return eventName(source)
	}
	if p.Kind() == domain.PersonNamed {
		if who, _, ok := strings.Cut(string(p), ","); ok && strings.Contains(who, "@") {
			return who
		}
	}
	return string(p)
}

// label is the short name of a person for a narrow cell: the part of an email before its @, else the name as of gives it.
// It is the one rule for a person in a table cell; the full name belongs in the cell's title.
func (n personNames) label(p domain.Person) string { return shortName(n.of(p)) }

// shortName is the part of a name before its @, exactly as written, or the name itself without one.
func shortName(full string) string {
	if local, _, ok := strings.Cut(full, "@"); ok && local != "" {
		return local
	}
	return full
}

// login is the login of a forge account, and empty for any other person or an account never seen here.
func (n personNames) login(p domain.Person) string { return n[p] }

// namesOf reads the logins of the forge accounts among ps. A failed read leaves them unnamed rather than failing the
// page, which then shows their keys.
func (s *server) namesOf(ctx context.Context, ps ...domain.Person) personNames {
	n := personNames{}
	if a, ok := accountOf(ctx); ok {
		n[a.Key()] = a.Login
	}
	var keys []domain.Person
	for _, p := range ps {
		if _, known := n[p]; !known && p.Kind() == domain.PersonForge {
			keys = append(keys, p)
		}
	}
	if len(keys) == 0 || s.deps.People == nil {
		return n
	}
	found, err := s.deps.People.Logins(ctx, keys)
	if err != nil {
		slog.WarnContext(ctx, "read the logins of people", "err", err)
	}
	for p, login := range found {
		n[p] = login
	}
	return n
}

// person reads the signed-in person from the configured header. Without one the request is refused, since
// the proxy in front would have sent it.
func (s *server) person(next http.Handler) http.Handler {
	byPerson := s.byHeader(next)
	if s.deps.SignIn != nil {
		byPerson = s.session(next)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if value, ok := bearerOf(r); ok && s.deps.Services != nil && strings.HasPrefix(value, domain.ServiceTokenPrefix) {
			s.asService(w, r, next, value)
			return
		}
		byPerson.ServeHTTP(w, r)
	})
}

func (s *server) byHeader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.Header.Get(s.cfg.UserHeader))
		if name == "" || len(name) > maxPersonLen || strings.ContainsFunc(name, unicode.IsControl) {
			http.Error(w, "sign in first", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), personKey{}, domain.Person(name))))
	})
}
