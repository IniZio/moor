package web

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// HomeEditor reads a file of the team's home as its branch holds it now, and saves a new text of it as the person
// signed in, so the forge records the change as theirs.
type HomeEditor interface {
	Open(ctx context.Context, path string) (HomeFile, error)
	// Save answers domain.ErrConflict when the file moved on from s.Base and domain.ErrPushRefused when the forge
	// refused the person's write.
	Save(ctx context.Context, a domain.ForgeAccount, s HomeSave) (HomeSaved, error)
	// Propose opens a pull request of the new text as the forge's app, for a person the sign-in header names, who has
	// no forge account to write with. It answers domain.ErrConflict as Save does.
	Propose(ctx context.Context, who domain.Person, s HomeSave) (HomeSaved, error)
}

// HomeFile is a file of the home at the head of its branch. Blob names Text, and is the base of the next save.
type HomeFile struct {
	Repo                     domain.Repo
	Branch, Path, Text, Blob string
}

// HomeSave is a new text of a file over the blob it was edited from, committed to the home's branch, or with
// PullRequest to a branch of the person's own and a pull request from it.
type HomeSave struct {
	Path, Text, Message, Base string
	PullRequest               bool
}

// HomeSaved is a save made: the commit, the file's new blob, the branch written and the pull request's page.
type HomeSaved struct {
	Commit                    domain.Commit
	Blob, Branch, PullRequest string
}

// ErrNoHomeFile is a path the home's branch does not hold.
var ErrNoHomeFile = errors.New("the team home holds no such file")

func (s *server) homeRoutes(r chi.Router) {
	if s.deps.HomeEdit == nil {
		return
	}
	r.Get("/home/edit/*", s.homeEditor)
	r.Post("/api/home/files/*", s.saveHomeFile)
	if s.deps.Try != nil {
		r.Post("/api/home/try", s.tryDraft)
	}
}

// homePath is the file the route names, refused when it climbs out of the home or is not clean.
func homePath(r *http.Request) (string, bool) {
	p := chi.URLParam(r, "*")
	return p, cleanHomePath(p)
}

func cleanHomePath(p string) bool {
	return p != "" && path.Clean(p) == p && !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "..")
}

func (s *server) homeEditor(w http.ResponseWriter, r *http.Request) {
	p, ok := homePath(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	f, err := s.deps.HomeEdit.Open(r.Context(), p)
	switch {
	case errors.Is(err, ErrNoHomeFile):
		s.notFound(w, r)
		return
	case err != nil:
		serverError(w, r, err)
		return
	}
	render(w, r, http.StatusOK, editorPage(s.pageData(r), s.editorOf(r.Context(), f)))
}

func (s *server) saveHomeFile(w http.ResponseWriter, r *http.Request) {
	p, ok := homePath(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	in := HomeSave{Path: p, Text: r.FormValue("text"), Message: strings.TrimSpace(r.FormValue("message")), Base: r.FormValue("base"), PullRequest: r.FormValue("to") == "pr"}
	if in.Message == "" {
		render(w, r, http.StatusUnprocessableEntity, toastResponse("Say what changed, in one line."))
		return
	}
	f, err := s.deps.HomeEdit.Open(ctx, p)
	if err != nil {
		serverError(w, r, err)
		return
	}
	if why := cannotSave(ctx, f.Repo); why != "" {
		render(w, r, http.StatusForbidden, editRefused(why, false))
		return
	}
	a, person := accountOf(ctx)
	if !person {
		s.proposeHomeFile(w, r, f, in)
		return
	}
	saved, err := s.deps.HomeEdit.Save(ctx, a, in)
	switch {
	case errors.Is(err, domain.ErrConflict):
		s.offerNewer(w, r, p)
	case errors.Is(err, domain.ErrPushRefused) && !in.PullRequest:
		render(w, r, http.StatusForbidden, editRefused(f.Branch+" of "+string(f.Repo.Path)+" refused your push. It may take changes only through a pull request.", true))
	case errors.Is(err, domain.ErrPushRefused):
		render(w, r, http.StatusForbidden, editRefused(string(f.Repo.Path)+" refused your push, so nothing is saved.", false))
	case errors.Is(err, domain.ErrSignedOut):
		http.Error(w, "sign in again", http.StatusUnauthorized)
	case err != nil:
		serverError(w, r, err)
	case in.PullRequest:
		render(w, r, http.StatusOK, editOpened(saved.PullRequest, "Opened a pull request on "+string(f.Repo.Path)+" from "+saved.Branch+", as @"+a.Login+". "+f.Branch+" is unchanged until it merges."))
	default:
		render(w, r, http.StatusOK, editSaved(saved.Blob, "Committed "+saved.Commit.Short()+" \""+in.Message+"\" to "+f.Branch+" of "+string(f.Repo.Path)+" as @"+a.Login+". The next task uses it."))
	}
}

// proposeHomeFile saves for a person the sign-in header names: always a pull request the app opens, never a push.
func (s *server) proposeHomeFile(w http.ResponseWriter, r *http.Request, f HomeFile, in HomeSave) {
	who, _ := namedPerson(r.Context())
	in.PullRequest = true
	saved, err := s.deps.HomeEdit.Propose(r.Context(), who, in)
	switch {
	case errors.Is(err, domain.ErrConflict):
		s.offerNewer(w, r, f.Path)
	case errors.Is(err, domain.ErrPushRefused):
		render(w, r, http.StatusForbidden, editRefused(string(f.Repo.Path)+" refused the pull request, so nothing is saved.", false))
	case err != nil:
		serverError(w, r, err)
	default:
		render(w, r, http.StatusOK, editOpened(saved.PullRequest, "Opened a pull request on "+string(f.Repo.Path)+" from "+saved.Branch+" for "+string(who)+". "+f.Branch+" is unchanged until it merges."))
	}
}

// namedPerson is the person the sign-in header names, false for a forge account, a service or no one.
func namedPerson(ctx context.Context) (domain.Person, bool) {
	if _, ok := accountOf(ctx); ok {
		return "", false
	}
	p := personOf(ctx)
	return p, p != "" && p.Kind() == domain.PersonNamed
}

// offerNewer answers a save over a file that moved on with the newer text, which becomes the base; the text typed stays.
func (s *server) offerNewer(w http.ResponseWriter, r *http.Request, p string) {
	newer, err := s.deps.HomeEdit.Open(r.Context(), p)
	if err != nil {
		serverError(w, r, err)
		return
	}
	render(w, r, http.StatusConflict, editConflict(newer))
}

// cannotSave says why the person may not save to the home's repository, or nothing when they may.
func cannotSave(ctx context.Context, repo domain.Repo) string {
	_, forge := accountOf(ctx)
	if _, named := namedPerson(ctx); !forge && !named {
		return saveNeedsPerson(ctx)
	}
	if sightOf(ctx).Refusal(repo) != "" {
		return "You can read " + string(repo.Path) + " here but not push to it, so you cannot save this file."
	}
	return ""
}

func saveNeedsPerson(ctx context.Context) string {
	if _, ok := personOf(ctx).Service(); ok {
		return "A service token cannot save a home file. Sign in as yourself to save it."
	}
	return "Only a person signed in can save a home file here."
}
