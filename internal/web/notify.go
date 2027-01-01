package web

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// Notify keeps who hears what, and which tasks and asks wait on whom.
type Notify interface {
	Watches(ctx context.Context) (map[domain.Person]domain.Watches, error)
	SetWatch(ctx context.Context, p domain.Person, scope string, on bool) error
	PushPeople(ctx context.Context, repo domain.Repo) ([]domain.Person, error)
	KnownPeople(ctx context.Context) ([]domain.Person, error)
	// OpenAsks reads the asks of the tasks that no one has answered or superseded, in one read.
	OpenAsks(ctx context.Context, ids []domain.TaskID) ([]domain.Ask, error)
	// InboxOf reads, from since on, what may hold something for p: asks with their tasks, and p's ended tasks.
	InboxOf(ctx context.Context, p domain.Person, since time.Time) (domain.InboxRead, error)
	Seen(ctx context.Context, p domain.Person, ids []domain.TaskID) (map[domain.TaskID]time.Time, error)
	// InboxStamp changes whenever anything InboxOf or Seen reads for p in the sight changes.
	InboxStamp(ctx context.Context, p domain.Person, sight domain.Sight) (string, error)
	MarkSeen(ctx context.Context, p domain.Person, id domain.TaskID) error
	MarkAllSeen(ctx context.Context, p domain.Person, ids []domain.TaskID) (map[domain.TaskID]time.Time, error)
	RestoreSeen(ctx context.Context, p domain.Person, was map[domain.TaskID]time.Time) error
	ClaimNotices(ctx context.Context) ([]domain.Notice, error)
}

// PushSub is a browser's Web Push subscription as its page sends it.
type PushSub struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

// Pusher keeps the portal's Web Push key and its subscriptions.
type Pusher interface {
	PushSender
	PublicKey(ctx context.Context) (string, error)
	Subscribe(ctx context.Context, p domain.Person, sub PushSub) error
	Unsubscribe(ctx context.Context, endpoint string) error
}

// audience is who the asks of tasks can reach, with names for the @ mentions in their text.
func (s *server) audience(ctx context.Context, tasks []domain.Task) (domain.Audience, personNames, error) {
	starters := make([]domain.Person, len(tasks))
	for i, t := range tasks {
		starters[i] = t.StartedBy
	}
	watches, err := s.deps.Notify.Watches(ctx)
	if err != nil {
		return domain.Audience{}, nil, err //nolint:wrapcheck // the store names it
	}
	known, err := s.deps.Notify.KnownPeople(ctx)
	if err != nil {
		return domain.Audience{}, nil, err //nolint:wrapcheck // the store names it
	}
	authors := s.authorsOf(ctx, tasks)
	people := slices.Concat(starters, known, slices.Collect(maps.Values(authors)))
	names := s.namesOf(ctx, people...)
	pushers := map[domain.Repo][]domain.Person{}
	savers := map[string][]domain.Person{}
	var specNames map[string]domain.SpecName
	return domain.Audience{
		Watches: watches,
		Author:  func(t domain.Task) domain.Person { return authors[t.ID] },
		Push: func(r domain.Repo) []domain.Person {
			if _, ok := pushers[r]; !ok {
				pushers[r], _ = s.deps.Notify.PushPeople(ctx, r)
			}
			return pushers[r]
		},
		Named: func(a domain.Ask) []domain.Person {
			return domain.Mentions(a.Text, people, func(p domain.Person) []string { return []string{string(p), names.login(p)} })
		},
		Savers: func(file string) []domain.Person {
			if _, ok := savers[file]; !ok {
				savers[file] = s.saversOf(ctx, file)
			}
			return savers[file]
		},
		SpecNameOf: func(file string) domain.SpecName {
			if specNames == nil {
				specNames = s.specNames(ctx)
			}
			return specNames[file]
		},
	}, names, nil
}

// specNames is the name the tasks of each saved task carry, by file, as the saved tasks read now: none when they do not.
func (s *server) specNames(ctx context.Context) map[string]domain.SpecName {
	out := map[string]domain.SpecName{}
	if s.deps.Specs == nil {
		return out
	}
	files, err := s.deps.Specs.TaskSpecs(ctx)
	if err != nil {
		slog.Warn("notify: read the saved tasks' names", "err", err)
		return out
	}
	for _, f := range files {
		if f.Valid() {
			out[f.File] = f.Spec.Name
		}
	}
	return out
}

// saversOf lists who saved each version of the saved task in file, or of the organisation settings, none when the portal
// keeps none or the history does not read.
func (s *server) saversOf(ctx context.Context, file string) []domain.Person {
	var entries []domain.SettingsEntry
	var err error
	switch domain.SpecKindOf(file) {
	case domain.SavedTaskKind:
		if s.deps.TaskSpecs != nil {
			entries, err = s.deps.TaskSpecs.History(ctx, file)
		}
	case domain.SettingsKind:
		if s.deps.Settings != nil {
			entries, err = s.deps.Settings.History(ctx)
		}
	case domain.RepoSpecKind, domain.TaskSpecKind, domain.BoxKind:
	}
	if err != nil {
		slog.Warn("notify: read who saved a document", "file", file, "err", err)
		return nil
	}
	out := make([]domain.Person, len(entries))
	for i, e := range entries {
		out[i] = e.SavedBy
	}
	return out
}

// toLine words who an ask reaches, as to: Mia, Ken (watching this saved task) · Ana (started it).
func toLine(d domain.AskReach, t domain.Task, names personNames) string {
	var order []string
	groups := map[string][]string{}
	for _, r := range d.To {
		if _, ok := groups[r.Why]; !ok {
			order = append(order, r.Why)
		}
		groups[r.Why] = append(groups[r.Why], names.label(r.Person))
	}
	parts := make([]string, len(order))
	for i, why := range order {
		parts[i] = strings.Join(groups[why], ", ") + " (" + why + ")"
	}
	line := "to: " + strings.Join(parts, " · ")
	if d.Nobody && t.Spec != nil {
		line += " · nobody watches this saved task"
	}
	return line
}

func watchToast(name string, on bool) string {
	if on {
		return "You watch " + name + ". Its questions, proposals, blocked requests and ends reach your Inbox."
	}
	return "You no longer watch " + name + ". Only what involves you reaches your Inbox from it."
}

// putLevel watches or stops watching a scope. The field stays "level" for the callers that set a level before: all
// watches, participating stops watching, and ignore is refused as there is no such choice any more.
func (s *server) putLevel(w http.ResponseWriter, r *http.Request) {
	level, scope, label := r.FormValue("level"), r.FormValue("scope"), r.FormValue("label")
	switch {
	case level == "ignore":
		http.Error(w, "There is no ignore. A person watches a repository or a saved task, or does not: send level all or participating.", http.StatusBadRequest)
		return
	case (level != "all" && level != "participating") || (!strings.HasPrefix(scope, "repo:") && !strings.HasPrefix(scope, "spec:")) || len(scope) > 300 || len(label) > 200:
		http.Error(w, "a level is all, to watch, or participating, to stop watching, for a scope that is repo: or spec: and a name", http.StatusBadRequest)
		return
	}
	if err := s.deps.Notify.SetWatch(r.Context(), personOf(r.Context()), scope, level == "all"); err != nil {
		serverError(w, r, err)
		return
	}
	on := level == "all"
	if view := r.FormValue("view"); view == "menu" || view == "form" {
		render(w, r, http.StatusOK, watchItemResponse(watchPick{Scope: scope, Name: label, On: on}, view == "form", watchToast(label, on)))
		return
	}
	// A page that lists what is watched reads itself again when it hears this.
	w.Header().Set("HX-Trigger", "watches")
	w.Header().Set("HX-Reswap", "none")
	var undo undoAction
	if !on {
		undo = undoStop(scope, label)
	}
	render(w, r, http.StatusOK, actionToast(toastOK, watchToast(label, on), undo))
}

func (s *server) pushKey(w http.ResponseWriter, r *http.Request) {
	key, err := s.deps.Push.PublicKey(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"key": key})
}

func (s *server) pushSubscribe(w http.ResponseWriter, r *http.Request) {
	var sub PushSub
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&sub) != nil || !strings.HasPrefix(sub.Endpoint, "https://") || sub.Keys.P256dh == "" || sub.Keys.Auth == "" {
		http.Error(w, "a subscription needs an https endpoint and its keys", http.StatusBadRequest)
		return
	}
	var err error
	if r.Method == http.MethodDelete {
		err = s.deps.Push.Unsubscribe(r.Context(), sub.Endpoint)
	} else {
		err = s.deps.Push.Subscribe(r.Context(), personOf(r.Context()), sub)
	}
	if err != nil {
		serverError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) notifyRoutes(r chi.Router) {
	if s.deps.Notify == nil {
		return
	}
	r.Put("/api/notify/levels", s.putLevel)
	r.Get("/repos", s.repoWatchPage)
	r.Get("/inbox/watching", watchingRedirect)
	if s.deps.Push != nil {
		r.Get("/api/push/key", s.pushKey)
		r.Post("/api/push/subscription", s.pushSubscribe)
		r.Delete("/api/push/subscription", s.pushSubscribe)
	}
}
