package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/machine"
	"github.com/IniZio/moor/internal/repospec"
	"github.com/IniZio/moor/internal/settings"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/web"
	"github.com/IniZio/moor/internal/wire"
)

// runners serves the runner side of the portal: POST /runner/join and the link at GET /runner/link.
type runners struct {
	machines *machine.Service
	releases *releases
	control  *machine.Control
	db       *store.Store
	hs       *link.Server
	holder   string
	log      *slog.Logger

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	// away counts each link from its accept until its going-away close is sent, so a stop mid-handshake waits too.
	away sync.WaitGroup
	// stopping ends when the process is told to stop, before its HTTP drain, so every link can go away at once.
	stopping context.Context
}

// sessionsOf saves agents' sessions where results' files go, and nothing on a portal with no blob store.
func sessionsOf(cfg config, db *store.Store) *machine.Sessions {
	if !keepsFiles(cfg.blobStore) {
		return nil
	}
	return &machine.Sessions{Blobs: cfg.blobStore, Keep: db.SaveSession, Saved: db.SavedSession}
}

// runnerSources are where a start reads its repository's setup line and warm state.
type runnerSources struct {
	keyboard *conversation.Keyboard
	tookUp   func(context.Context, []domain.TaskID)
	home     skillSource
	warm     machine.Warm
	reads    *readSets
	git      machine.GitCache
	specs    *repospec.Service
	heads    func(context.Context, domain.Repo) (domain.WarmHead, error)
	// public tells whether the forge serves a repository with no token.
	public func(context.Context, domain.Repo) (bool, error)
	// slug is the GitHub App's public name, which names moor's bot in the commits of a task an event started.
	slug func(context.Context) string
	// reports is the task service the machines report to.
	reports machine.Tasks
}

func newRunners(ctx context.Context, cfg config, db *store.Store, tasks *task.Service, svc *settings.Service, from runnerSources) *runners {
	rn := &runners{db: db, holder: holderOf(cfg), log: slog.Default(), stopping: ctx}
	rn.ctx, rn.cancel = context.WithCancel(context.WithoutCancel(ctx))
	rn.machines = machine.New(db, tasks, systemClock{}, cfg.publicURL).WithRunnerArgs(joinArgs(cfg.runnerArgs))
	rel := releasesOf(cfg, rn.log)
	rn.releases, _ = rel.(*releases)
	rn.control = machine.NewControl(machine.ControlConfig{
		Store: db, Boxes: db, Tasks: from.reports, Clock: systemClock{}, Access: newTokens(cfg.secretKey).scoped(cfg.publicURL), Logins: db.Logins, Names: db.Names, AppSlug: from.slug,
		BoxEnv: ruleEnv(svc, from.specs, cfg.home.repo, domain.BoxProxy, rn.log), DeskEnv: ruleEnv(svc, nil, cfg.home.repo, domain.DeskProxy, rn.log), Setup: readsFirst(from.reads, setupLines(from.home, lockedSpec(db, cfg.home.repo))), EtcHosts: specEtcHosts(lockedSpec(db, cfg.home.repo)), Admit: admitStart(from.reads, from.home), Settings: db.LatestSettings, RepoSpec: newestOf(db), Home: cfg.home.repo, TaskSpec: ownSpec(db), Images: cfg.images, Lock: taskLocks(db, from.home, from.heads), Readable: readableRepos(svc, from.reads), Public: from.public, FillLock: db.FillLock, Cloned: db.RecordClone, Refused: svc.RecordBlocked, Usage: db.KeepUsage, Transcript: recordTranscript(tasks), Locked: db.LockedImages, Tick: cfg.linkTick, Holder: rn.holder, KeepEnded: cfg.keepEnded, CPUFloor: &cfg.cpuFloor, SwapFloor: cfg.swapFloorBytes(), Log: rn.log,
		Releases: rel, Warm: from.warm, GitCache: from.git, Sessions: sessionsOf(cfg, db),
		StartsEnded: func(ctx context.Context, id domain.TaskID) (string, bool, error) {
			return inbound.StartsEnded(ctx, db, id)
		},
		AnswersDue: answersDue(db),
		Typing:     from.keyboard.Typing,
		TookUp:     from.tookUp,
	})
	rn.wg.Go(func() { rn.control.Expire(rn.ctx) })
	if u, err := url.Parse(cfg.publicURL); err == nil && u.Host != "" {
		rn.hs, _ = link.NewServer(link.ServerConfig{Host: link.HostOf(u), Keys: keys{db}, Presence: presence{db, rn.holder}, Offer: offerOf(rel)})
		context.AfterFunc(ctx, rn.hs.Drain)
	}
	return rn
}

// releasesOf is where runners find this portal's build. A dev build has no release to name.
func releasesOf(cfg config, log *slog.Logger) machine.Releases {
	if cfg.runnerReleaseURL == "" {
		return nil
	}
	if cfg.build == "" || cfg.build == "dev" {
		log.Warn("runner-release-url is set but this portal is a dev build, which no release holds: runners are not updated")
		return nil
	}
	return newReleases(cfg.runnerReleaseURL, cfg.build, &http.Client{Timeout: time.Minute})
}

// offerOf names in the welcome the build a runner should run, so it updates before it serves the link.
func offerOf(rel machine.Releases) func(context.Context, link.Accepted) (wire.Update, bool) {
	if rel == nil {
		return nil
	}
	return func(ctx context.Context, a link.Accepted) (wire.Update, bool) {
		u, _, ok := rel.Update(ctx, peerOf(a))
		return u, ok
	}
}

// peerOf is the runner a link came from. A kube runner is updated by its deployment, not over the link.
func peerOf(a link.Accepted) machine.Peer {
	p := machine.Peer{ID: a.Runner, Gen: a.Gen, Build: a.Build, OS: a.OS, Arch: a.Arch, Content: a.Content}
	if a.Facts != nil {
		p.Provider, p.RoomByBox = a.Facts.Provider, a.Facts.RoomByBox
	}
	return p
}

// holderOf names this replica in the machines it holds links for. With an internal address it is that
// address, which another replica dials for a terminal hop. Without one it is unique and not dialled.
func holderOf(cfg config) string {
	if cfg.internalURL != "" {
		return cfg.internalURL
	}
	host, _ := os.Hostname()
	return host + "-" + strings.ToLower(rand.Text()[:6])
}

// terms is the link control seen as the web's terminals.
type terms struct{ *machine.Control }

// boxes is the link control seen as the desk's Box start, which only the task's own token asks for.
type forgeClones struct{ control *machine.Control }

func (f forgeClones) ForgeClone(ctx context.Context, id domain.TaskID, repo domain.Repo, ref string) (wire.ForgeCloneReply, error) {
	out, err := f.control.ForgeClone(ctx, id, repo, ref)
	if err != nil {
		return out, fmt.Errorf("clone %s: %w", repo, err)
	}
	return out, nil
}

type boxes struct {
	control *machine.Control
	tokens  tokens
}

func (b boxes) VerifyTask(id domain.TaskID, token string) bool { return b.tokens.VerifyTask(id, token) }

func (b boxes) EnsureBox(ctx context.Context, id domain.TaskID, name domain.BoxName, fresh bool, reason string) (wire.BoxAnswer, error) {
	out, err := b.control.EnsureBox(ctx, id, name, fresh, reason)
	if err != nil {
		return wire.BoxAnswer{}, fmt.Errorf("start the Box: %w", err)
	}
	return wire.BoxAnswer{
		Name: name.Field(), Reach: out.Reach, Tree: out.Tree,
		Box: out.Result, Reason: out.Reason, Restarted: out.Restarted, SetupFailed: out.SetupFailed,
		PutBack: out.PutBack, StateFailed: out.StateFailed, Setup: out.Setup,
	}, nil
}

func (b boxes) StopBox(ctx context.Context, id domain.TaskID, name domain.BoxName) error {
	if err := b.control.StopBox(ctx, id, name); err != nil {
		return fmt.Errorf("stop the Box: %w", err)
	}
	return nil
}

func (b boxes) BoxesOf(ctx context.Context, id domain.TaskID) ([]domain.NamedBox, error) {
	out, err := b.control.BoxesOf(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("list the Boxes: %w", err)
	}
	return out, nil
}

func (b boxes) BoxExec(ctx context.Context, id domain.TaskID, name domain.BoxName, command string) (wire.BoxExecStarted, error) {
	out, err := b.control.BoxExec(ctx, id, name, command)
	if err != nil {
		return out, fmt.Errorf("exec in the Box: %w", err)
	}
	return out, nil
}

func (b boxes) BoxExecWait(ctx context.Context, id domain.TaskID, name domain.BoxName, n, seconds int) (wire.BoxExecResult, error) {
	out, err := b.control.BoxExecWait(ctx, id, name, n, seconds)
	if err != nil {
		return out, fmt.Errorf("wait for the exec: %w", err)
	}
	return out, nil
}

func (b boxes) BoxExecKill(ctx context.Context, id domain.TaskID, name domain.BoxName, n int) (wire.BoxExecResult, error) {
	out, err := b.control.BoxExecKill(ctx, id, name, n)
	if err != nil {
		return out, fmt.Errorf("kill the exec: %w", err)
	}
	return out, nil
}

func (t terms) TermAttach(ctx context.Context, id domain.TaskID, a wire.TermAttach) (io.ReadWriteCloser, error) {
	st, err := t.Control.TermAttach(ctx, id, a)
	if err != nil {
		return nil, fmt.Errorf("terminal: %w", err)
	}
	return st, nil
}

func (t terms) BoxShell(ctx context.Context, id domain.TaskID, name domain.BoxName, s wire.Size) (io.ReadWriteCloser, error) {
	st, err := t.Control.BoxShell(ctx, id, name, s)
	if err != nil {
		return nil, fmt.Errorf("box shell: %w", err)
	}
	return st, nil
}

func (t terms) BoxSSH(ctx context.Context, id domain.TaskID, name domain.BoxName, key string, resume bool) (io.ReadWriteCloser, error) {
	st, err := t.Control.BoxSSH(ctx, id, name, key, resume)
	if err != nil {
		return nil, fmt.Errorf("ssh: %w", err)
	}
	return st, nil
}

func (t terms) BoxScreen(ctx context.Context, id domain.TaskID, name domain.BoxName, steer bool) (io.ReadWriteCloser, error) {
	st, err := t.Control.BoxScreen(ctx, id, name, steer)
	if err != nil {
		return nil, fmt.Errorf("screen: %w", err)
	}
	return st, nil
}

// acts are the task actions of a Run page. A cancel also sends its stop at once over a link this
// replica holds, rather than on the holder's next tick.
type acts struct {
	*task.Service
	control *machine.Control
}

func (a acts) Cancel(ctx context.Context, id domain.TaskID) (task.Outcome, error) {
	out, err := a.Service.Cancel(ctx, id)
	if err == nil {
		a.control.Stop(context.WithoutCancel(ctx), out.Effects)
	}
	return out, err //nolint:wrapcheck // the web branches on the task service's own errors
}

// End answers once the held Box the task worked in is free, within half the request's time, so a delete of the Box or
// the next task in it is taken at once.
func (a acts) End(ctx context.Context, id domain.TaskID) (task.Outcome, error) {
	out, err := a.Service.End(ctx, id)
	if err == nil {
		wait, cancel := context.WithTimeout(ctx, web.RequestDeadline/2)
		a.control.GivenBack(wait, out.Task)
		cancel()
	}
	return out, err //nolint:wrapcheck // the web branches on the task service's own errors
}

// mount serves the runner routes beside next. Without a public URL no runner can sign a proof, so
// the runner routes are not served.
func (rn *runners) mount(next http.Handler) http.Handler {
	if rn.hs == nil {
		return next
	}
	r := chi.NewRouter()
	r.Post("/runner/join", rn.join)
	r.Get("/runner/link", rn.link)
	r.Mount("/", next)
	return r
}

// close ends every link this replica holds and waits for them. Once stopping, it first lets each link send its
// going-away close, which cancelling would cut off.
func (rn *runners) close() {
	if rn.stopping.Err() != nil {
		sent := make(chan struct{})
		go func() { rn.away.Wait(); close(sent) }()
		select {
		case <-sent:
		case <-time.After(goAwayWait):
		}
	}
	rn.cancel()
	rn.wg.Wait()
}

const goAwayWait = 2 * time.Second

type joinRequest struct {
	ID        string `json:"id"`
	Token     string `json:"token"`
	Name      string `json:"name"`
	PublicKey []byte `json:"public_key"`
}

func (rn *runners) join(w http.ResponseWriter, r *http.Request) {
	var in joinRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		http.Error(w, "the body is not a join: id, token, name and public_key", http.StatusBadRequest)
		return
	}
	err := rn.machines.Join(r.Context(), machine.JoinInput{ID: domain.RunnerID(in.ID), Token: in.Token, Name: in.Name, PubKey: in.PublicKey})
	switch {
	case err == nil:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"id": in.ID})
	case errors.Is(err, machine.ErrBadJoin):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, domain.ErrJoinRefused):
		http.Error(w, "the join token is unknown, used or expired: add the host again in the portal", http.StatusForbidden)
	case errors.Is(err, domain.ErrExists):
		http.Error(w, fmt.Sprintf("a host named %q is already enrolled: add -name <another name> to the join line and run it again", in.Name), http.StatusConflict)
	default:
		rn.log.Error("join", "err", err)
		http.Error(w, "the join could not be stored, try again", http.StatusInternalServerError)
	}
}

// link accepts a runner's link, runs the handshake against the stored key and serves the link until
// it ends. The link lives on the replica's context, not the request's.
func (rn *runners) link(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return
	}
	rn.wg.Add(1)
	defer rn.wg.Done()
	rn.away.Add(1)
	acc, err := rn.hs.Handshake(rn.ctx, c)
	if err != nil {
		rn.away.Done()
		rn.log.Info("link refused", "err", err)
		return
	}
	s, err := link.NewSession(rn.ctx, c, false)
	if err != nil {
		rn.away.Done()
		rn.log.Warn("link session", "machine", acc.Runner, "err", err)
		return
	}
	rn.log.Info("linked", "machine", acc.Runner, "gen", acc.Gen, "build", acc.Build)
	if _, err := rn.db.NoteCan(rn.ctx, acc.Runner, acc.Gen, acc.Facts); err != nil {
		rn.log.Warn("what the host can do not recorded", "machine", acc.Runner, "err", err)
	}
	unsent := context.AfterFunc(rn.stopping, func() { defer rn.away.Done(); _ = s.GoAway() })
	defer func() {
		if unsent() {
			rn.away.Done()
		}
	}()
	if err := rn.control.Serve(rn.ctx, peerOf(acc), session{s}); err != nil {
		rn.log.Info("link ended", "machine", acc.Runner, "err", err)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(rn.ctx), 5*time.Second)
	defer cancel()
	if err := rn.db.Unlinked(ctx, acc.Runner, acc.Gen); err != nil {
		rn.log.Warn("unlinked not recorded", "machine", acc.Runner, "err", err)
	}
}

type session struct{ *link.Session }

func (s session) Open(ctx context.Context, op wire.Kind, body, out any) (machine.Stream, error) {
	st, err := s.Session.Open(ctx, op, body, out)
	if err != nil {
		return nil, fmt.Errorf("link: %w", err)
	}
	return st, nil
}

type keys struct{ db *store.Store }

func (k keys) Lookup(ctx context.Context, id domain.RunnerID) (ed25519.PublicKey, error) {
	m, err := k.db.Machine(ctx, id)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return nil, fmt.Errorf("host %s: %w", id, domain.ErrUnknownRunner)
	case err != nil:
		return nil, fmt.Errorf("host %s: %w", id, err)
	case len(m.PubKey) == 0:
		return nil, fmt.Errorf("host %s: %w", id, domain.ErrUnknownRunner)
	case !m.RevokedAt.IsZero():
		return m.PubKey, fmt.Errorf("host %s: %w", id, domain.ErrRevokedRunner)
	}
	return m.PubKey, nil
}

type presence struct {
	db     *store.Store
	holder string
}

func (p presence) Linked(ctx context.Context, id domain.RunnerID, build string) (int64, error) {
	gen, err := p.db.Linked(ctx, id, build, p.holder, time.Now().UTC())
	if err != nil {
		return 0, fmt.Errorf("presence: %w", err)
	}
	return gen, nil
}

func (p presence) Unlinked(ctx context.Context, id domain.RunnerID, gen int64) error {
	if err := p.db.Unlinked(ctx, id, gen); err != nil {
		return fmt.Errorf("presence: %w", err)
	}
	return nil
}
