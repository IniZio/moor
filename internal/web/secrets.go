package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// orgScope is the scope of the secrets the org settings name, as a listed secret shows it.
const orgScope = "org"

// secretsView is the list of one scope's secrets. ID is the section's element, URL the route of the list and of each
// secret under it, and Saved the event after which the section draws itself again.
type secretsView struct {
	ID, URL, Saved, Scope string
	Chips                 []domain.SecretChip
	Names                 personNames
	ReadOnly              bool
	// New draws the form that stores a secret no document names yet.
	New bool
}

func (v secretsView) chipURL(name string) string {
	parts := strings.Split(name, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return v.URL + "/" + strings.Join(parts, "/")
}

func (v secretsView) setBy(c domain.SecretChip) string {
	if c.SetBy == "" {
		return ""
	}
	return v.Names.of(c.SetBy)
}

// stored says whether a value is stored, and if so by whom and when, leaving out who for a value stored before the
// portal kept it.
func (v secretsView) stored(c domain.SecretChip) string {
	if !c.Set() {
		return "Not stored"
	}
	at := c.SetAt.UTC().Format("2006-01-02 15:04") + " UTC"
	if by := v.setBy(c); by != "" {
		return "Stored by " + by + ", " + at
	}
	return "Stored " + at
}

// use says what an org secret is for, from the document's rules: its first host and how many more share it, or what a
// GitHub App's field does. A repository's secret has no line.
func (v secretsView) use(c domain.SecretChip) string {
	switch {
	case v.Scope != orgScope:
		return ""
	case strings.HasSuffix(c.Name, "/"+domain.FieldPrivateKey):
		return "Signs in as the GitHub App"
	case strings.HasSuffix(c.Name, "/"+domain.FieldWebhookSecret):
		return "Checks GitHub's events"
	case len(c.Hosts) == 0:
		return ""
	}
	if more := len(c.Hosts) - 1; more > 0 {
		return "Used for " + c.Hosts[0].String() + ", and " + strconv.Itoa(more) + " more"
	}
	return "Used for " + c.Hosts[0].String()
}

type jsonSecret struct {
	Name  string     `json:"name"`
	Set   bool       `json:"set"`
	Scope string     `json:"scope"`
	SetBy string     `json:"set_by,omitempty"`
	SetAt *time.Time `json:"set_at,omitempty"`
}

func (v secretsView) json() []jsonSecret {
	out := make([]jsonSecret, len(v.Chips))
	for i, c := range v.Chips {
		out[i] = jsonSecret{Name: c.Name, Set: c.Set(), Scope: v.Scope, SetBy: v.setBy(c)}
		if c.Set() {
			at := c.SetAt
			out[i].SetAt = &at
		}
	}
	return out
}

func (s *server) withNames(r *http.Request, v secretsView) secretsView {
	by := make([]domain.Person, len(v.Chips))
	for i, c := range v.Chips {
		by[i] = c.SetBy
	}
	v.Names = s.namesOf(r.Context(), by...)
	return v
}

// readSecretValue reads the value a person typed, from the form a browser sends or a JSON body. It never goes back.
func readSecretValue(w http.ResponseWriter, r *http.Request) (string, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	var value string
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var body struct {
			Value string `json:"value"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "the body is not the JSON of a secret's value", http.StatusBadRequest)
			return "", false
		}
		value = body.Value
	} else {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "the form could not be read", http.StatusBadRequest)
			return "", false
		}
		value = r.PostForm.Get("value")
	}
	if value == "" {
		refusal(w, r, http.StatusBadRequest, "Type the value to store.")
		return "", false
	}
	return value, true
}

// settingsRoutes are the org settings document and the secrets it names. Only a person writes either.
func (s *server) settingsRoutes(r chi.Router) {
	people := r.With(peopleOnly)
	r.Get("/api/settings", s.getSettings)
	people.Put("/api/settings", s.putSettings)
	r.Post("/api/settings/check", s.checkSettings)
	r.Get("/api/settings/versions", s.versions)
	r.Get("/api/settings/versions/{n}", s.version)
	const one = "/api/settings/secrets/{credential}/{field}"
	r.Get("/api/settings/secrets", s.orgSecrets)
	people.Post("/api/settings/secrets", s.newOrgSecret)
	people.Put(one, s.putOrgSecret)
	people.Delete(one, s.deleteOrgSecret)
}

func (s *server) orgSecretsView(r *http.Request) (secretsView, error) {
	chips, err := s.deps.Settings.Secrets(r.Context())
	if err != nil {
		return secretsView{}, err //nolint:wrapcheck // the service names what it read
	}
	_, isService := personOf(r.Context()).Service()
	v := secretsView{ID: "settings-secrets", URL: "/api/settings/secrets", Saved: "settings-saved", Scope: orgScope, Chips: chips, ReadOnly: isService, New: true}
	return s.withNames(r, v), nil
}

// orgSecrets lists the secrets the settings name or that have a value stored, each with who stored its value and when:
// a browser gets them drawn.
func (s *server) orgSecrets(w http.ResponseWriter, r *http.Request) {
	v, err := s.orgSecretsView(r)
	if err != nil {
		serverError(w, r, err)
		return
	}
	if isHTMX(r) {
		render(w, r, http.StatusOK, secretChips(v))
		return
	}
	writeJSON(w, http.StatusOK, v.json())
}

func orgSecretOf(r *http.Request) domain.OrgSecretSet {
	return domain.OrgSecretSet{Name: domain.SecretKey(chi.URLParam(r, "credential"), chi.URLParam(r, "field")), By: personOf(r.Context())}
}

// putOrgSecret stores the value a person typed for a secret, which no document need name yet. The value goes to the
// service and never back.
func (s *server) putOrgSecret(w http.ResponseWriter, r *http.Request) {
	value, ok := readSecretValue(w, r)
	if !ok {
		return
	}
	in := orgSecretOf(r)
	in.Value = value
	err := s.deps.Settings.SetSecret(r.Context(), in)
	s.wroteOrgSecret(w, r, in, err, "Stored the value of "+in.Name+". Tasks use it from now on.")
}

// newOrgSecret stores the value of a secret a person named in the form under the list.
func (s *server) newOrgSecret(w http.ResponseWriter, r *http.Request) {
	value, ok := readSecretValue(w, r)
	if !ok {
		return
	}
	in := domain.OrgSecretSet{Name: r.PostForm.Get("name"), Value: value, By: personOf(r.Context())}
	err := s.deps.Settings.SetSecret(r.Context(), in)
	s.wroteOrgSecret(w, r, in, err, "Stored the value of "+in.Name+". Tasks use it from now on.")
}

func (s *server) deleteOrgSecret(w http.ResponseWriter, r *http.Request) {
	in := orgSecretOf(r)
	err := s.deps.Settings.RemoveSecret(r.Context(), in)
	s.wroteOrgSecret(w, r, in, err, "Deleted the value of "+in.Name+". Tasks stop using it now.")
}

// orgSecretForm and repoSecretForm say what a secret's name may be.
const (
	orgSecretForm  = "A secret is named name/value, name/private_key or name/webhook_secret, with a name of lower-case letters, digits, dots, dashes or underscores."
	repoSecretForm = "A secret's name is lower-case letters, digits, dots, dashes or underscores."
)

// secretWritten answers a refused set or delete, form saying what a name may be, and is true when there is none.
func secretWritten(w http.ResponseWriter, r *http.Request, name, form string, err error) bool {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		refusal(w, r, http.StatusNotFound, "No value is stored for "+name+". Reload the page.")
	case errors.Is(err, domain.ErrBadSettings):
		refusal(w, r, http.StatusBadRequest, form)
	case err != nil:
		serverError(w, r, err)
	default:
		return true
	}
	return false
}

// wroteOrgSecret answers a set or a delete. A browser gets the list drawn again.
func (s *server) wroteOrgSecret(w http.ResponseWriter, r *http.Request, in domain.OrgSecretSet, err error, msg string) {
	if !secretWritten(w, r, in.Name, orgSecretForm, err) {
		return
	}
	if !isHTMX(r) {
		writeJSON(w, http.StatusOK, map[string]any{"name": in.Name, "set": in.Value != ""})
		return
	}
	view, err := s.orgSecretsView(r)
	if err != nil {
		serverError(w, r, err)
		return
	}
	render(w, r, http.StatusOK, secretsSaved(view, msg))
}
