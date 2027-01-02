package web

import (
	"cmp"
	"context"
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

//go:embed static
var staticFiles embed.FS

// Config holds what an operator sets. UserHeader names the request header that carries the signed-in person.
type Config struct {
	UserHeader     string
	OrgName        string
	TrustedOrigins []string
	// InternalSecret is shared by the portal replicas, which send it on a terminal hop. Without it no
	// replica hops and none takes a hop.
	InternalSecret string
	// RelinkWait bounds how long a desk's Box ask waits for its running task's runner to link again. Zero is 30s.
	RelinkWait time.Duration
	// BoxProgress is how often a box_start under way tells the desk it still waits. Zero is 15s.
	BoxProgress time.Duration
	// BoxWait bounds how long box_start waits for a Box's setup before it answers that the setup goes on. Zero is 4m.
	BoxWait time.Duration
	// PublicURL is the portal's own address. Left empty, a result's files load no file of their version.
	PublicURL string
	// Build names the build serving the pages, which each carry it in their head. Left empty, it reads "dev".
	Build string
	// ReleaseURL is where releases live, each under v<build>. Left empty, /install.sh says the portal publishes no command.
	ReleaseURL string
	// DirectSignIn sends a signed-out browser straight to the SignIn's provider, with no sign-in page.
	DirectSignIn bool
	// Poll is how often a stream and a task_wait read the database. Zero is 1s.
	Poll time.Duration
	// UseEvery is how often an open ssh connection or portal shell into a held Box notes its use. Zero is useEvery.
	UseEvery time.Duration
	// ScreenKey signs the addresses that open a Box's screen. Left empty, the portal shows no screen.
	ScreenKey []byte
	// Stopping closes when this replica begins to stop. A Box wait open then answers that it goes on. Nil never closes.
	Stopping <-chan struct{}
}

// SettingsService is what the settings screen needs.
type SettingsService interface {
	Current(ctx context.Context) (domain.SettingsVersion, error)
	Check(text string) []domain.SettingsProblem
	Save(ctx context.Context, in domain.SettingsSave) (domain.SettingsSaved, error)
	History(ctx context.Context) ([]domain.SettingsEntry, error)
	// DiffFrom is every line of text against version base, which a proposal of the settings is over.
	DiffFrom(ctx context.Context, base int, text string) ([]domain.DiffLine, error)
	// Secrets is the state of each secret the newest version names or that has a value stored, with no value.
	Secrets(ctx context.Context) ([]domain.SecretChip, error)
	// Newest is the newest version's settings, which name the GitHub App the Connections tab shows.
	Newest(ctx context.Context) (domain.Settings, error)
	// SetSecret stores the value of a secret, and RemoveSecret drops it. Neither saves a version.
	SetSecret(ctx context.Context, in domain.OrgSecretSet) error
	RemoveSecret(ctx context.Context, in domain.OrgSecretSet) error
	// YourKeys are a person's agent keys, each with whether they stored their own value and when, never the value.
	// SetYourKey stores the person's own value of one, and RemoveYourKey drops it.
	YourKeys(ctx context.Context, who domain.Person) ([]domain.OwnKey, error)
	SetYourKey(ctx context.Context, in domain.OwnKeySet) error
	RemoveYourKey(ctx context.Context, who domain.Person, connection string) error
}

// RepositoryList is the repositories the forge's app is installed on, as last fetched.
type RepositoryList interface {
	List(ctx context.Context) domain.RepositoryList
}

// SurfaceLinks says why the link to a chat surface is not open, as the portal kept it: empty while it is, and false when
// none was kept.
type SurfaceLinks interface {
	SurfaceLink(ctx context.Context, surface string) (reason string, kept bool, err error)
}

// Deps are the parts the server calls.
type Deps struct {
	// Keyboard is shared with the machine control, which holds its lines back while a person is in the middle of one.
	// Left nil, the portal keeps its own.
	Keyboard *conversation.Keyboard
	// ScreenSeat holds, per task, the steering viewer of its screen on this replica, shared with ScreenHands.
	ScreenSeat *conversation.Keyboard
	// SSHHere holds the ssh connections open into Boxes on this replica. Left nil, the portal keeps its own.
	SSHHere  *conversation.SSHHere
	Settings SettingsService
	// Links is why the link to Slack is not open. Left nil, Connections says nothing of it.
	Links SurfaceLinks
	// RepoSpecs is the repository specs. Left nil, the portal serves none.
	RepoSpecs RepoSpecService
	// PromptSettings is the GitHub access a repository's settings give the prompts started there. Left nil, the pages
	// and tools say nothing of it.
	PromptSettings PromptSettings
	// TaskSpecs is the saved tasks kept in the portal's own store. Left nil, the portal serves none.
	TaskSpecs TaskSpecService
	// SpecForms writes the saved task form onto a saved task's document. Left nil, a saved task opens as YAML only.
	SpecForms SpecForms
	// SettingsForms writes the General and Network rows onto the settings document. Left nil, Settings opens as YAML only.
	SettingsForms SettingsForms
	Specs         SpecSource
	Start         TaskStarter
	Act           TaskActions
	// Messages keeps the lines people type to a task's agent as rows of its conversation. Left nil, none are kept.
	Messages MessageRecorder
	// Notes keeps what a person reads beside those lines: a line that was not typed, a wake from the terminal. Left nil,
	// none are kept.
	Notes    conversation.Noter
	Reposts  Reposter
	Tasks    TaskReader
	Machines MachineService
	// RunnerReleases names the runner build a host takes. Left nil, the portal publishes no runner.
	RunnerReleases RunnerReleases
	// PlaceTaskOf is a queued task as machine id weighs it in its room, with ahead the run it waits behind and def the default host.
	// Left nil, a task is weighed by its slots and the run ahead of it alone.
	PlaceTaskOf func(t domain.Task, ahead domain.TaskID, def, id domain.RunnerID, room domain.Room) domain.PlaceTask
	Terms       Terminals
	// Shells opens a shell in a task's Box. Left nil, the portal serves none.
	Shells BoxShells
	// SSH joins a person's ssh to a Box's SSH server. Left nil, the portal carries none.
	SSH BoxSSHs
	// Screens opens a viewer on a Box's display. Left nil, the portal shows no screen.
	Screens BoxScreens
	// ScreenLog keeps who took over and handed back a task's screen. Left nil, none is kept; the agent is told all the same.
	ScreenLog ScreenLog
	// Run starts a task spec by hand, and Events reads the events of tasks for their titles. Both may be left nil.
	Run     SpecRunner
	Events  domain.EventReaders
	Proxies ProxyAPI
	Results Results
	// TaskSpec reads the spec version a task ran under, whose outputs say where its case rows are. Left nil, every task has
	// the zero spec: the default words and nothing declared.
	TaskSpec func(ctx context.Context, t domain.Task) (domain.TaskSpec, error)
	// FileResults says the portal keeps published files in a blob store. Left false, the desk is not offered the publish tool.
	FileResults bool
	Skills      Skills
	// TaskTokens checks a desk's bearer on the MCP server. Left nil, the portal serves no MCP.
	TaskTokens TaskTokens
	Asks       Asks
	// Replies posts the agent's reply where a person mentioned the GitHub App. Left nil, the desk is not offered the reply tool.
	Replies Replies
	// Echo posts a line a person typed in moor to the chat thread its task was started on. Left nil, it posts none.
	Echo conversation.Echo
	// Notify and Push serve levels, the Inbox and Web Push. Left nil, the portal offers none.
	Notify Notify
	Push   Pusher
	Boxes  Boxes
	Forge  Forge
	// TaskStarts starts the saved tasks a task's saved task lists. Left nil, the desk is not offered the task_start tool.
	TaskStarts TaskStarts
	// NamedTasks keeps the tasks a thread's agent names. Left nil, the desk is not offered the task_name and task_done tools.
	NamedTasks NamedTasks
	// NamedList reads the tasks a thread's agent named, for the task's page. Left nil, the page lists none.
	NamedList    NamedLister
	Blocked      BlockedRequests
	Repositories RepositoryService
	// App is the GitHub App's public name. Left nil, the repositories screen links no install page.
	App AppInfo
	// Repos is the repositories a task may start on. Left nil, the task box offers none.
	Repos RepositoryList
	// Home links the files of the organisation's home on its forge. It may be left nil, and the screens then name a file
	// without a link.
	Home HomeFiles
	// HomeRepo is the repository the organisation's home is fetched from, empty for a home that is no repository.
	HomeRepo domain.Repo
	// SignIn is the portal's own sign-in. Without it the person is read from Config.UserHeader.
	SignIn SignIn
	// Connect links a person's GitHub account to them. Left nil, Your keys says connecting is not set up.
	Connect Connect
	// Sights reads what a person sees outside a request, which a push keeps to. Left nil, everyone sees every repository.
	Sights Sights
	// HomeEdit edits the home's files as the person signed in. It may be left nil, and the editor is then not served.
	HomeEdit HomeEditor
	// HomeTries runs a spec at a home ref against its baseline and compares them. Left nil, no Try is served.
	HomeTries HomeTries
	// HeldOuts reads the held-out runs a merged home change started. Left nil, the Run page shows none.
	HeldOuts HeldOuts
	// HeldOut starts the held-out run of each saved task spec version. Left nil, a save starts none.
	HeldOut SpecHeldOut
	// Experiments reads an experiment's tasks for its compare. Left nil, or with no HomeTries, none is served.
	Experiments Experiments
	// Services are the service tokens automation signs in with. Left nil, no service signs in.
	Services ServiceTokens
	// People names the forge accounts that signed in, and may be left nil, when screens show people as stored.
	People People
	// Schedules words the schedules of saved tasks and finds their next start. Left nil, the screens show the cron as it
	// is written and no next start.
	Schedules Schedules
	// Pauses keeps the pauses of saved tasks. Left nil, no saved task can be paused.
	Pauses SpecPauses
	// Announce tells a repository's channel what an ended task found. Left nil, no channel is told.
	Announce Announcer
	// BoxList reads the tasks of the Boxes page. Left nil, the portal serves neither the page nor GET /api/boxes.
	BoxList BoxLister
	// HeldBoxes makes, deletes and lists the Boxes people hold. Left nil, the Boxes page lists none and offers no New Box.
	HeldBoxes HeldBoxKeeper
	BoxStarts BoxStarts
	// BoxCommands keeps what was run in each held Box. Left nil, none is kept and the pages show none.
	BoxCommands BoxCommands
	// BoxSpecs keeps each held Box's own lines for its maker. Left nil, the portal serves no /api/boxes/{ref}/spec.
	BoxSpecs BoxSpecKeeper
	// BoxLines lists a Box's own hosts for its page's "May reach". Left nil, the page lists none.
	BoxLines BoxLinesReader
	// Now is the clock the ages and durations read, and is time.Now when left nil.
	Now func() time.Time
}

type server struct {
	cfg         Config
	deps        Deps
	talk        *conversation.Service
	screenSeat  *conversation.Keyboard
	sshOpen     *conversation.SSHHere
	originHosts []string
	// public is PublicURL as a policy source, empty when it is not an http or https address.
	public string
}

// newServer is the server with the conversation of tasks over its parts.
func newServer(cfg Config, deps Deps) *server {
	deps.Keyboard = cmp.Or(deps.Keyboard, &conversation.Keyboard{})
	deps.ScreenSeat = cmp.Or(deps.ScreenSeat, &conversation.Keyboard{})
	deps.SSHHere = cmp.Or(deps.SSHHere, &conversation.SSHHere{})
	talk := conversation.New(conversation.Deps{
		Tasks: deps.Tasks, Newer: deps.Tasks, Now: deps.Now, Act: deps.Act, Lines: deps.Terms, Peers: peers{secret: cfg.InternalSecret},
		Asks: deps.Asks, Messages: deps.Messages, Notes: deps.Notes, Echo: deps.Echo, Keyboard: deps.Keyboard,
	})
	return &server{cfg: cfg, deps: deps, talk: talk, screenSeat: deps.ScreenSeat, sshOpen: deps.SSHHere, originHosts: hostsOf(cfg.TrustedOrigins), public: policySource(cfg.PublicURL)}
}

// New builds the portal's handler. Every route but the health checks and the static files needs a person.
func New(cfg Config, deps Deps) (http.Handler, error) {
	if err := cfg.personSource(deps); err != nil {
		return nil, err
	}
	guard := http.NewCrossOriginProtection()
	for _, origin := range cfg.TrustedOrigins {
		if err := guard.AddTrustedOrigin(origin); err != nil {
			return nil, fmt.Errorf("web: trusted origin %q: %w", origin, err)
		}
	}
	static, err := fs.Sub(staticFiles, "static")
	if err != nil {
		return nil, fmt.Errorf("web: static files: %w", err)
	}
	cfg.Build = cmp.Or(cfg.Build, "dev")
	s := newServer(cfg, deps)
	s.warmJoin()
	r := chi.NewRouter()
	r.Use(middleware.RequestID, requestLog(os.Stdout), middleware.Recoverer)
	s.openRoutes(r, static, guard.Handler)
	s.internalRoutes(r)
	s.proxyRoutes(r)
	s.resultRoutes(r)
	s.skillRoutes(r)
	s.mcpRoutes(r)
	s.askRoutes(r)
	r.Group(func(r chi.Router) {
		r.Use(guard.Handler, s.person)
		r.Get("/", s.homePage)
		r.Get("/tasks", s.tasksPage)
		r.With(s.onTask(seeTask)).Get("/tasks/{id}", s.runPage)
		r.With(s.onTask(seeTask)).Get("/tasks/{id}/{part}", s.runPage)
		r.Get("/hosts", s.machinesPage)
		r.Get("/settings", s.settingsPage)
		r.Get("/settings/connections", s.connectionsPage)
		r.Get("/settings/network", s.networkPage)
		r.Get("/api/me", s.me)
		r.Get("/api/task-specs", s.taskSpecs)
		r.Post("/api/task-specs/{name}/run", s.runSpec)
		r.Get("/api/tasks", s.listTasks)
		r.Post("/api/tasks", s.startTask)
		r.Get("/api/tasks/events", s.taskListEvents)
		r.Get("/api/inbox/events", s.inboxEvents)
		s.taskRoutes(r)
		s.personAskRoutes(r)
		s.notifyRoutes(r)
		s.inboxRoutes(r)
		s.tryRoutes(r)
		s.machineRoutes(r)
		s.boxListRoutes(r)
		s.serviceTokenRoutes(r)
		s.repositoryRoutes(r)
		s.pickRoutes(r)
		s.homeRoutes(r)
		s.settingsRoutes(r)
	})
	return r, nil
}

func (s *server) taskRoutes(r chi.Router) {
	see, change := r.With(s.onTask(seeTask)), r.With(s.onTask(changeTask))
	see.Get("/api/tasks/{id}", s.taskSnapshot)
	see.Get("/api/tasks/{id}/events", s.runEvents)
	see.Get("/api/tasks/{id}/terminal", s.terminal)
	if s.deps.Shells != nil {
		see.Get("/api/tasks/{id}/box-shell", s.boxShell)
	}
	see.Get("/api/tasks/{id}/screen", s.routed("/screen", s.screenHere))
	if s.servesScreens() {
		r.With(s.onTask(watchScreen)).Post("/api/tasks/{id}/box-screen/address", s.screenAddressFor)
		r.With(s.onTask(watchScreen)).Post("/api/tasks/{id}/box-screen/hand", s.screenHandFor)
	}
	change.Post("/api/tasks/{id}/input", s.input)
	change.Post("/api/tasks/{id}/stop", s.stopTask)
	change.Post("/api/tasks/{id}/end", s.endTask)
	r.With(s.onTask(startFromTask)).Post("/api/tasks/{id}/retry", s.retryTask)
	change.Post("/api/tasks/{id}/repost", s.repostTask)
	change.Post("/api/tasks/{id}/blocked/{bid}", s.decideBlocked)
	if s.deps.SSH != nil {
		r.Get("/api/ssh/{name}", s.boxSSH)
	}
}

func cached(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Service-Worker-Allowed", "/")
		next.ServeHTTP(w, r)
	})
}

// openRoutes are the health checks, the static files and the answer for a path the portal lacks. None needs a person.
func (s *server) openRoutes(r chi.Router, static fs.FS, guard func(http.Handler) http.Handler) {
	s.signInRoutes(r, guard)
	r.NotFound(s.notFound)
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	r.Get("/readyz", s.readyz)
	s.installRoute(r)
	s.joinRoute(r)
	r.Get(coreScriptPath, s.coreScript)
	r.Handle("/static/*", http.StripPrefix("/static/", cached(http.FileServerFS(static))))
	s.screenRoutes(r)
}

// readyz says the process serves. It asks nothing of the database or any other part.
func (s *server) readyz(w http.ResponseWriter, _ *http.Request) {
	_, _ = w.Write([]byte("ok\n"))
}
