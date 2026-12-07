package web

import (
	"context"
	"encoding/json"
	"fmt"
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
	NotifyLevels(ctx context.Context) (map[domain.Person]domain.Levels, error)
	SetNotifyLevel(ctx context.Context, p domain.Person, scope string, level domain.Level) error
	PushPeople(ctx context.Context, repo domain.Repo) ([]domain.Person, error)
	KnownPeople(ctx context.Context) ([]domain.Person, error)
	AsksOf(ctx context.Context, ids []domain.TaskID) ([]domain.Ask, error)
	Seen(ctx context.Context, p domain.Person, ids []domain.TaskID) (map[domain.TaskID]time.Time, error)
	MarkSeen(ctx context.Context, p domain.Person, id domain.TaskID) error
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
	levels, err := s.deps.Notify.NotifyLevels(ctx)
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
	return domain.Audience{
		Levels: levels,
		Author: func(t domain.Task) domain.Person { return authors[t.ID] },
		Push: func(r domain.Repo) []domain.Person {
			if _, ok := pushers[r]; !ok {
				pushers[r], _ = s.deps.Notify.PushPeople(ctx, r)
			}
			return pushers[r]
		},
		Named: func(a domain.Ask) []domain.Person {
			return domain.Mentions(a.Text, people, func(p domain.Person) []string { return []string{string(p), names.login(p)} })
		},
	}, names, nil
}

// toLine words who an ask reaches, as to: Mia, Ken (watching this saved task) · Ana (started it).
func toLine(d domain.AskReach, t domain.Task, names personNames) string {
	var order []string
	groups := map[string][]string{}
	for _, r := range d.To {
		if _, ok := groups[r.Why]; !ok {
			order = append(order, r.Why)
		}
		groups[r.Why] = append(groups[r.Why], names.of(r.Person))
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

// forYouOf reads what holds something for the person within f's scope from their own asks and ended tasks, not from a
// page of the list: the newest forYouBound tasks that may hold one, and what holds one among them, newest first.
func (s *server) forYouOf(ctx context.Context, f domain.TaskFilter) ([]domain.TaskListing, []domain.ForYouItem, error) {
	if s.deps.Notify == nil {
		return nil, nil, nil
	}
	f.ForYou, f.Me, f.Limit, f.Before = true, personOf(ctx), forYouBound, domain.TaskCursor{}
	list, err := s.deps.Tasks.ListTasks(ctx, f)
	if err != nil {
		return nil, nil, fmt.Errorf("list tasks for you: %w", err)
	}
	return list.Items, s.forYou(ctx, list.Items), nil
}

// forYou lists what the person has to do with among items, newest first, and says no more without a Notify.
func (s *server) forYou(ctx context.Context, items []domain.TaskListing) []domain.ForYouItem {
	if s.deps.Notify == nil || len(items) == 0 {
		return nil
	}
	ids := make([]domain.TaskID, len(items))
	tasks := make([]domain.Task, len(items))
	for i, it := range items {
		ids[i], tasks[i] = it.Task.ID, it.Task
	}
	me := personOf(ctx)
	asks, err1 := s.deps.Notify.AsksOf(ctx, ids)
	seen, err2 := s.deps.Notify.Seen(ctx, me, ids)
	aud, _, err3 := s.audience(ctx, tasks)
	if err1 != nil || err2 != nil || err3 != nil {
		return nil
	}
	return domain.ForYou(domain.ForYouInput{Me: me, Tasks: tasks, Asks: asks, Seen: seen, Aud: aud, Now: s.now()})
}

// notifyPick is the Notify menu of one scope: a task spec's, or a repository's for a task with no spec.
type notifyPick struct {
	Scope, Label string
	Level        domain.Level
}

func (s *server) pickFor(ctx context.Context, scope, label string) *notifyPick {
	if s.deps.Notify == nil {
		return nil
	}
	levels, err := s.deps.Notify.NotifyLevels(ctx)
	if err != nil {
		return nil
	}
	l := levels[personOf(ctx)][scope]
	if l == "" {
		l = domain.Participating
	}
	return &notifyPick{Scope: scope, Label: label, Level: l}
}

func (p notifyPick) vals() string {
	b, _ := json.Marshal(map[string]string{"scope": p.Scope, "label": p.Label})
	return string(b)
}

var levelWords = []struct {
	Level domain.Level
	Name  string
}{{domain.Participating, "Participating"}, {domain.WatchAll, "All"}, {domain.Ignore, "Ignore"}}

const levelHelp = "Participating: tasks you started, asks that name you. All: every ask and home change. Ignore: nothing."

func levelToast(label string, l domain.Level) string {
	switch l {
	case domain.WatchAll:
		return "Your level for " + label + " is all. Every ask and home change of it reaches you."
	case domain.Ignore:
		return "Your level for " + label + " is ignore. Only an ask that names you reaches you."
	case domain.Participating:
	}
	return "Your level for " + label + " is participating. Tasks you started and asks that name you reach you."
}

func (s *server) putLevel(w http.ResponseWriter, r *http.Request) {
	level, ok := domain.ParseLevel(r.FormValue("level"))
	scope, label := r.FormValue("scope"), r.FormValue("label")
	if !ok || (!strings.HasPrefix(scope, "repo:") && !strings.HasPrefix(scope, "spec:")) || len(scope) > 300 || len(label) > 200 {
		http.Error(w, "a level is participating, all or ignore, for a scope that is repo: or spec: and a name", http.StatusBadRequest)
		return
	}
	if err := s.deps.Notify.SetNotifyLevel(r.Context(), personOf(r.Context()), scope, level); err != nil {
		serverError(w, r, err)
		return
	}
	w.Header().Set("HX-Reswap", "none")
	render(w, r, http.StatusOK, toastResponse(levelToast(label, level)))
}

type notificationsView struct {
	Page  page
	Specs []string
	Repos []string
	Mine  domain.Levels
}

func (v notificationsView) Level(scope string) domain.Level {
	if l := v.Mine[scope]; l != "" {
		return l
	}
	return domain.Participating
}

func (s *server) notificationsPage(w http.ResponseWriter, r *http.Request) {
	levels, err := s.deps.Notify.NotifyLevels(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	v := notificationsView{Page: s.pageData(r), Mine: levels[personOf(r.Context())]}
	menu := s.repoMenu(r.Context())
	entries, err := s.specEntries(r.Context(), menu.Seen)
	if err != nil {
		serverError(w, r, err)
		return
	}
	for _, e := range entries {
		if e.Name != "" {
			v.Specs = append(v.Specs, e.Name)
		}
	}
	for _, repo := range menu.Seen {
		v.Repos = append(v.Repos, repo.String())
	}
	render(w, r, http.StatusOK, notificationsPage(v))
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
	r.Get("/notifications", s.notificationsPage)
	r.Put("/api/notify/levels", s.putLevel)
	if s.deps.Push != nil {
		r.Get("/api/push/key", s.pushKey)
		r.Post("/api/push/subscription", s.pushSubscribe)
		r.Delete("/api/push/subscription", s.pushSubscribe)
	}
}
