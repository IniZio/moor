package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// ServiceTokens are the tokens automation signs in with, as service:<name>, seeing every repository.
type ServiceTokens interface {
	Create(ctx context.Context, name string, by domain.Person) (string, error)
	List(ctx context.Context) ([]domain.ServiceToken, error)
	Revoke(ctx context.Context, name string) error
	Resolve(ctx context.Context, value string) (string, error)
}

const msgOnlyPeople = "Only a person can do this, not a service token."

func (s *server) serviceTokenRoutes(r chi.Router) {
	if s.deps.Services == nil {
		return
	}
	r.Get("/api/service-tokens", s.listServiceTokens)
	r.With(peopleOnly).Post("/api/service-tokens", s.createServiceToken)
	r.With(peopleOnly).Delete("/api/service-tokens/{name}", s.revokeServiceToken)
}

func bearerOf(r *http.Request) (string, bool) {
	return strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// asService serves a request that carries a service token, as that service with the zero Sight, which sees all.
func (s *server) asService(w http.ResponseWriter, r *http.Request, next http.Handler, value string) {
	name, err := s.deps.Services.Resolve(r.Context(), value)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		http.Error(w, "the service token is not valid", http.StatusUnauthorized)
	case err != nil:
		serverError(w, r, err)
	default:
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), personKey{}, domain.ServicePerson(name))))
	}
}

// peopleOnly refuses a service what only a person may do: settings, machines and service tokens.
func peopleOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if personOf(r.Context()).Kind() == domain.PersonService {
			refusal(w, r, http.StatusForbidden, msgOnlyPeople)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type jsonServiceToken struct {
	Name      string    `json:"name"`
	Token     string    `json:"token,omitempty"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *server) listServiceTokens(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Services.List(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	by := make([]domain.Person, len(list))
	for i, t := range list {
		by[i] = t.CreatedBy
	}
	names := s.namesOf(r.Context(), by...)
	out := make([]jsonServiceToken, len(list))
	for i, t := range list {
		out[i] = jsonServiceToken{Name: t.Name, CreatedBy: names.of(t.CreatedBy), CreatedAt: t.CreatedAt}
	}
	writeJSON(w, http.StatusOK, map[string]any{"service_tokens": out})
}

func (s *server) createServiceToken(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Send the token's name as JSON."})
		return
	}
	by := personOf(r.Context())
	value, err := s.deps.Services.Create(r.Context(), in.Name, by)
	switch {
	case errors.Is(err, domain.ErrBadServiceName):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "A name is 1 to 40 lowercase letters, digits and hyphens."})
	case errors.Is(err, domain.ErrExists):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "A service token named " + in.Name + " already exists."})
	case err != nil:
		serverError(w, r, err)
	default:
		writeJSON(w, http.StatusCreated, jsonServiceToken{Name: in.Name, Token: value, CreatedBy: s.namesOf(r.Context(), by).of(by), CreatedAt: s.now()})
	}
}

func (s *server) revokeServiceToken(w http.ResponseWriter, r *http.Request) {
	err := s.deps.Services.Revoke(r.Context(), chi.URLParam(r, "name"))
	switch {
	case errors.Is(err, domain.ErrNotFound):
		http.NotFound(w, r)
	case err != nil:
		serverError(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
