package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// msgNoServiceKeys refuses a service token every route of Your keys: only a person holds keys of their own.
const msgNoServiceKeys = "A service token cannot store keys. Sign in as yourself."

// yourKeysView is the Your keys section: the signed-in person's agent keys, never a value. Setting names the row open on
// its value field, empty for none.
type yourKeysView struct {
	Keys    []domain.OwnKey
	Setting string
	GitHub  gitHubView
	now     time.Time
}

func (v yourKeysView) agentKeys() int {
	n := 0
	for _, k := range v.Keys {
		if len(k.Hosts) > 0 {
			n++
		}
	}
	return n
}

func (v yourKeysView) missing() int {
	n := 0
	for _, k := range v.Keys {
		if len(k.Hosts) > 0 && !k.Stored() {
			n++
		}
	}
	return n
}

// lead is the line after the section's name in the top bar, before the count of missing values.
func (v yourKeysView) lead() string {
	if n := v.agentKeys(); n != 1 {
		return strconv.Itoa(n) + " agent keys"
	}
	return "1 agent key"
}

// table is the person's keys as Connections rows: who stored a value is always them, so a row shows only when.
func (v yourKeysView) table() connectionsView {
	t := connectionsView{secretsView: secretsView{ID: "your-keys", URL: "/api/me/keys"}, Page: "/settings/keys", now: v.now}
	for _, k := range v.Keys {
		t.Keys = append(t.Keys, keyRow{
			Key: k.Connection, Name: k.Connection, Use: usedFor(k.AgentKey), Unused: len(k.Hosts) == 0, Why: missingWhy(k),
			Chip: domain.SecretChip{Name: k.Connection, SetAt: k.UpdatedAt}, Open: k.Connection == v.Setting && len(k.Hosts) > 0,
			Called: "your " + k.Connection + " key",
		})
	}
	return t
}

// usedFor says which agents call the key and on which hosts, as "claude · api.anthropic.com".
func usedFor(k domain.AgentKey) string {
	if len(k.Hosts) == 0 {
		return "No rule uses it yet"
	}
	hosts := make([]string, len(k.Hosts))
	for i, h := range k.Hosts {
		hosts[i] = h.String()
	}
	if len(k.Harnesses) == 0 {
		return strings.Join(hosts, ", ")
	}
	return strings.Join(k.Harnesses, ", ") + " · " + strings.Join(hosts, ", ")
}

// missingWhy says what goes wrong while the key is missing, empty when no agent needs it.
func missingWhy(k domain.OwnKey) string {
	if len(k.Harnesses) == 0 {
		return ""
	}
	return "a " + strings.Join(k.Harnesses, " or ") + " task you start is refused"
}

func setKeyHref(connection string) string { return "/settings/keys?set=" + url.QueryEscape(connection) }

// yourKeysRoutes are the signed-in person's own agent keys. A service token gets none of them.
func (s *server) yourKeysRoutes(r chi.Router) {
	own := r.With(ownKeysOnly)
	own.Get("/settings/keys", s.yourKeysPage)
	own.Get("/api/me/keys", s.listOwnKeys)
	own.Put("/api/me/keys/{connection}", s.putOwnKey)
	own.Delete("/api/me/keys/{connection}", s.deleteOwnKey)
	s.connectRoutes(own)
}

func ownKeysOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if personOf(r.Context()).Kind() == domain.PersonService {
			refusal(w, r, http.StatusForbidden, msgNoServiceKeys)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) yourKeysViewOf(r *http.Request) (yourKeysView, error) {
	keys, err := s.deps.Settings.YourKeys(r.Context(), personOf(r.Context()))
	if err != nil {
		return yourKeysView{}, err //nolint:wrapcheck // the service names what it read
	}
	return yourKeysView{Keys: keys, now: s.now()}, nil
}

func (s *server) yourKeysPage(w http.ResponseWriter, r *http.Request) {
	v, err := s.yourKeysViewOf(r)
	if err != nil {
		serverError(w, r, err)
		return
	}
	v.Setting = r.URL.Query().Get("set")
	if v.GitHub, err = s.gitHubOf(r); err != nil {
		serverError(w, r, err)
		return
	}
	render(w, r, http.StatusOK, yourKeysPage(s.settingsPageData(r), v))
}

type jsonOwnKey struct {
	Connection string     `json:"connection"`
	Hosts      []string   `json:"hosts"`
	Harnesses  []string   `json:"harnesses"`
	Stored     bool       `json:"stored"`
	UpdatedAt  *time.Time `json:"updated_at,omitempty"`
}

// listOwnKeys lists the person's agent keys, each with whether they stored a value and when. Never a value.
func (s *server) listOwnKeys(w http.ResponseWriter, r *http.Request) {
	v, err := s.yourKeysViewOf(r)
	if err != nil {
		serverError(w, r, err)
		return
	}
	out := make([]jsonOwnKey, len(v.Keys))
	for i, k := range v.Keys {
		out[i] = jsonOwnKey{Connection: k.Connection, Hosts: make([]string, len(k.Hosts)), Harnesses: append([]string{}, k.Harnesses...), Stored: k.Stored()}
		for j, h := range k.Hosts {
			out[i].Hosts[j] = h.String()
		}
		if k.Stored() {
			at := k.UpdatedAt
			out[i].UpdatedAt = &at
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) putOwnKey(w http.ResponseWriter, r *http.Request) {
	value, ok := readSecretValue(w, r)
	if !ok {
		return
	}
	in := domain.OwnKeySet{Person: personOf(r.Context()), Connection: chi.URLParam(r, "connection"), Value: value}
	err := s.deps.Settings.SetYourKey(r.Context(), in)
	s.wroteOwnKey(w, r, in.Connection, err, "Stored your "+in.Connection+" key.")
}

func (s *server) deleteOwnKey(w http.ResponseWriter, r *http.Request) {
	conn := chi.URLParam(r, "connection")
	err := s.deps.Settings.RemoveYourKey(r.Context(), personOf(r.Context()), conn)
	s.wroteOwnKey(w, r, conn, err, "Removed your "+conn+" key.")
}

// wroteOwnKey answers a set or a remove. A browser gets the list drawn again.
func (s *server) wroteOwnKey(w http.ResponseWriter, r *http.Request, conn string, err error, msg string) {
	switch {
	case errors.Is(err, domain.ErrNotAgentKey):
		refusal(w, r, http.StatusBadRequest, conn+" is not an agent key. Only a key a model rule of the organisation settings names can be your own.")
		return
	case errors.Is(err, domain.ErrNotFound):
		refusal(w, r, http.StatusNotFound, "You have no "+conn+" key stored. Reload the page.")
		return
	case err != nil:
		serverError(w, r, err)
		return
	}
	if !isHTMX(r) {
		writeJSON(w, http.StatusOK, map[string]any{"connection": conn, "stored": r.Method == http.MethodPut})
		return
	}
	v, err := s.yourKeysViewOf(r)
	if err != nil {
		serverError(w, r, err)
		return
	}
	render(w, r, http.StatusOK, yourKeysSaved(v, msg))
}
