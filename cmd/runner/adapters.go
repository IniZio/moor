package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/adapter/docker"
	"github.com/IniZio/moor/internal/adapter/herdr"
	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/adapter/transcript"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// dialer makes one link to the portal and sorts its failures into what the runner does next.
func dialer(cfg link.AgentConfig) func(ctx context.Context) (runner.Link, error) {
	return func(ctx context.Context) (runner.Link, error) {
		c, err := dialSpoken(ctx, cfg)
		var refused *link.RefusedError
		var update *link.UpdateRequiredError
		switch {
		case errors.Is(err, link.ErrRelinkLater):
			return nil, fmt.Errorf("%w: %w", runner.ErrRelink, err)
		case errors.As(err, &refused) && refused.Reason == "revoked":
			return nil, fmt.Errorf("%w: %w", runner.ErrRevoked, err)
		case errors.As(err, &refused), errors.As(err, &update):
			return nil, fmt.Errorf("%w: %w", runner.ErrFatal, err)
		case err != nil:
			return nil, fmt.Errorf("dial: %w", err)
		}
		s, err := link.NewSession(ctx, c, true)
		if err != nil {
			return nil, fmt.Errorf("dial: %w", err)
		}
		return session{s}, nil
	}
}

// dialSpoken links at this build's protocol, or at the older one a portal not yet upgraded speaks, so a runner that
// ships before its portal still links. Each dial tries the newest first, so the runner speaks it once the portal does.
func dialSpoken(ctx context.Context, cfg link.AgentConfig) (*websocket.Conn, error) {
	c, _, err := link.Dial(ctx, cfg)
	var update *link.UpdateRequiredError
	if errors.As(err, &update) && update.ServerProto >= wire.MinProto && update.ServerProto < wire.Proto && update.ServerProto >= update.MinProto {
		cfg.Proto = update.ServerProto
		c, _, err = link.Dial(ctx, cfg)
	}
	return c, err //nolint:wrapcheck // the caller sorts link's own errors
}

type session struct{ *link.Session }

func (s session) Accept(ctx context.Context) (runner.Stream, error) {
	st, err := s.Session.Accept(ctx)
	if err != nil {
		return nil, fmt.Errorf("accept: %w", err)
	}
	return st, nil
}

// host is the Docker adapter seen as the runner's host. The fence and the key are the same three
// numbers under two names.
type host struct{ d *docker.Docker }

// boxOf is the Box a port struct names, where empty is the main one.
func boxOf(n domain.BoxName) domain.BoxName {
	if n == "" {
		return domain.MainBox
	}
	return n
}

func keyOf(f wire.Fence) docker.Key {
	return docker.Key{Task: domain.TaskID(f.Task), Run: f.Run, Gen: f.Gen}
}

func (h host) Up(ctx context.Context, b runner.Box) error {
	spec := docker.Spec{
		Key: keyOf(b.Fence), Portal: b.Proxies.Portal, BoxToken: b.Proxies.BoxToken, DeskToken: b.Proxies.DeskToken, TaskToken: b.Proxies.TaskToken,
		Images: images(b.Images), Note: b.Note, NoBox: b.NoBox, BoxName: b.Name, Fresh: b.Fresh,
	}
	spec.EtcHosts = etcHosts(b.EtcHosts)
	for _, v := range b.Env {
		spec.BoxEnv = append(spec.BoxEnv, domain.EnvVar{Name: v.Name, Value: v.Value})
	}
	if w := b.Warm; w != nil {
		spec.Warm = &domain.WarmState{Key: w.Key, Image: w.Image, Volume: w.Volume, BuiltAt: w.BuiltAt, Commit: w.Commit}
	}
	if err := h.d.Up(ctx, spec); err != nil {
		return fmt.Errorf("up: %w", err)
	}
	return nil
}

func etcHosts(in []wire.EtcHost) []domain.EtcHost {
	var out []domain.EtcHost
	for _, h := range in {
		out = append(out, domain.EtcHost{Name: domain.HostPattern(h.Name), Addr: h.Addr})
	}
	return out
}

func images(im wire.Images) docker.Images {
	return docker.Images{Box: im.Box, Desk: im.Desk, Relay: im.Relay, Proxy: im.Proxy}
}

// Pull makes the images present on the host, with a start that needs one waiting on the same pull.
func (h host) Pull(ctx context.Context, im wire.Images) error {
	if err := h.d.Pull(ctx, docker.Images{Box: im.Box, Desk: im.Desk, Relay: im.Relay, Proxy: im.Proxy}); err != nil {
		return fmt.Errorf("pull: %w", err)
	}
	return nil
}

func (h host) BoxContent(ctx context.Context, im wire.Images) (string, error) {
	c, err := h.d.BoxContent(ctx, docker.Images{Box: im.Box})
	if err != nil {
		return "", fmt.Errorf("the Box image's content: %w", err)
	}
	return c, nil
}

// RemoveOldImages removes the images named before and not now, which no container uses and keep does not name.
func (h host) RemoveOldImages(ctx context.Context, im wire.Images, keep []string) ([]runner.RemovedImage, error) {
	got, err := h.d.RemoveOldImages(ctx, images(im), keep)
	out := make([]runner.RemovedImage, len(got))
	for i, g := range got {
		out[i] = runner.RemovedImage{Image: g.Image, Size: g.Size}
	}
	if err != nil {
		return out, fmt.Errorf("remove old images: %w", err)
	}
	return out, nil
}

func (h host) StartedOn(ctx context.Context, im wire.Images, harness string) (runner.StartedOn, error) {
	got, err := h.d.StartedOn(ctx, images(im), harness)
	if err != nil {
		return runner.StartedOn{}, fmt.Errorf("the task's images: %w", err)
	}
	return runner.StartedOn{BoxImage: got.BoxImage, Harness: got.Harness}, nil
}

// Usage reads the harness's transcript files below its reader's directory under the desk user's home.
func (h host) Usage(ctx context.Context, task, harness string) (*domain.Usage, error) {
	rd, ok := transcript.For(harness)
	if !ok {
		return nil, nil
	}
	const script = `d="$HOME/$1"; [ -d "$d" ] || exit 0; find "$d" -type f -name "*$2" -exec cat {} +`
	rwc, err := h.d.Exec(ctx, domain.TaskID(task), docker.Desk, "sh", "-c", script, "sh", rd.Dir, rd.Suffix)
	if err != nil {
		return nil, fmt.Errorf("read the transcript of %s: %w", task, err)
	}
	defer func() { _ = rwc.Close() }()
	u, err := rd.Read(rwc)
	if err != nil {
		return nil, fmt.Errorf("the transcript of %s: %w", task, err)
	}
	return &u, nil
}

func (h host) BuildWarm(ctx context.Context, b runner.WarmBuild) (runner.WarmBuilt, error) {
	repo := domain.Repo{Host: domain.RepoHost(b.Repo.Host), Path: domain.RepoPath(b.Repo.Path)}
	in := docker.WarmBuild{
		Key: b.Key, Task: domain.TaskID(b.Task), Checkout: docker.Checkout{URL: b.URL, Host: b.Repo.Host, Commit: b.Commit, Mirror: repo},
		Setup: b.Setup, Portal: b.Proxies.Portal, BoxToken: b.Proxies.BoxToken, GitCache: b.GitCache.Limits, GitCacheWait: b.GitCache.Wait,
	}
	if im := b.Images; im != nil {
		in.Images = docker.Images{Box: im.Box, Desk: im.Desk, Relay: im.Relay, Proxy: im.Proxy}
	}
	for _, p := range b.Patches {
		in.Patches = append(in.Patches, docker.Patch{Name: p.Name, Diff: p.Diff})
	}
	built, err := h.d.BuildWarmOutput(ctx, in)
	ws, out := built.State, runner.WarmBuilt{GitCache: built.GitCache}
	if oe := (*docker.OutputError)(nil); errors.As(err, &oe) {
		return out, &wire.Error{Code: wire.CodeInternal, Msg: err.Error() + "\n" + oe.Tail}
	}
	if err != nil {
		return out, fmt.Errorf("warm build: %w", err)
	}
	out.State = wire.WarmState{Key: ws.Key, Image: ws.Image, Volume: ws.Volume, BuiltAt: ws.BuiltAt, Commit: ws.Commit, Output: built.Output, ImageBytes: ws.ImageBytes}
	return out, nil
}

func (h host) RemoveWarm(ctx context.Context, keys []string) (wire.WarmRemoveReply, error) {
	got, err := h.d.RemoveWarm(ctx, keys)
	out := wire.WarmRemoveReply{Busy: got.Busy, Leftovers: got.Leftovers}
	for _, g := range got.Gone {
		out.Gone = append(out.Gone, wire.WarmGone{Key: g.Key, Image: g.Image, Volume: g.Volume, ImageBytes: g.ImageBytes, VolumeBytes: g.VolumeBytes})
	}
	if err != nil {
		return out, fmt.Errorf("remove warm states: %w", err)
	}
	return out, nil
}

func (h host) StopBox(ctx context.Context, f wire.Fence, name domain.BoxName) error {
	if err := h.d.StopBox(ctx, keyOf(f), name); err != nil {
		return fmt.Errorf("stop the Box: %w", err)
	}
	return nil
}

func (h host) StartBox(ctx context.Context, f wire.Fence, name domain.BoxName, hosts []wire.EtcHost) (bool, error) {
	started, err := h.d.StartBox(ctx, keyOf(f), name, etcHosts(hosts))
	if err != nil {
		return started, fmt.Errorf("start the Box: %w", err)
	}
	return started, nil
}

// keepingImages is a host that leaves the images of other releases alone, for a machine whose Docker other work shares.
type keepingImages struct{ host }

func (keepingImages) RemoveOldImages(context.Context, wire.Images, []string) ([]runner.RemovedImage, error) {
	return nil, nil
}

// Setup runs the repository's setup line in the task's Box.
func (h host) Setup(ctx context.Context, s runner.Setup, tail func(string)) (string, error) {
	got, err := h.d.SetupTail(ctx, domain.TaskID(s.Task), boxOf(s.Box), s.Line, tail)
	if err != nil {
		return "", fmt.Errorf("in the Box: %w", err)
	}
	return got, nil
}

func (h host) StartExec(ctx context.Context, task string, box domain.BoxName, command string) (int, error) {
	n, err := h.d.StartExec(ctx, domain.TaskID(task), boxOf(box), command)
	if err != nil {
		return 0, fmt.Errorf("in the Box: %w", err)
	}
	return n, nil
}

func (h host) LookExec(ctx context.Context, task string, box domain.BoxName, n int) (runner.ExecLook, error) {
	got, err := h.d.LookExec(ctx, domain.TaskID(task), boxOf(box), n)
	if err != nil {
		return runner.ExecLook{}, fmt.Errorf("in the Box: %w", err)
	}
	return runner.ExecLook(got), nil
}

func (h host) ReadExec(ctx context.Context, task string, box domain.BoxName, n int, off, size int64) (string, error) {
	got, err := h.d.ReadExec(ctx, domain.TaskID(task), boxOf(box), n, off, size)
	if err != nil {
		return "", fmt.Errorf("in the Box: %w", err)
	}
	return got, nil
}

func (h host) Resumed(ctx context.Context, f wire.Fence) (int, error) {
	n, err := h.d.Resumed(ctx, domain.TaskID(f.Task))
	if err != nil {
		return 0, fmt.Errorf("in the desk: %w", err)
	}
	return n, nil
}

// Checkout checks the task's repository out in its Box, or for a reader checkout in a container of the Box image, then
// through the mirror the reader names.
func (h host) Checkout(ctx context.Context, c runner.Checkout) (runner.CheckedOut, error) {
	in := docker.Checkout{URL: c.URL, Host: c.Host, Ref: c.Ref, Commit: c.Commit}
	if rd := c.Reader; rd != nil {
		in.Mirror, in.MirrorBound = rd.Mirror, rd.MirrorBound
		got, err := h.d.ReaderCheckout(ctx, keyOf(rd.Fence), images(rd.Images), in)
		if err != nil {
			return runner.CheckedOut{}, fmt.Errorf("before the Box: %w", err)
		}
		return runner.CheckedOut{What: got.What, Head: got.Head, Mirror: got.Mirror}, nil
	}
	got, err := h.d.Checkout(ctx, domain.TaskID(c.Task), boxOf(c.Box), in)
	if err != nil {
		return runner.CheckedOut{}, fmt.Errorf("in the Box: %w", err)
	}
	return runner.CheckedOut{What: got.What, Head: got.Head}, nil
}

func (h host) FillGitCache(ctx context.Context, f runner.GitCacheFill) (domain.GitCacheUse, error) {
	use, err := h.d.FillGitCache(ctx, docker.GitFill{Key: keyOf(f.Fence), Images: images(f.Images), Repo: f.Repo, URL: f.URL, Limits: f.GitCache.Limits, Wait: f.GitCache.Wait})
	if err != nil {
		return use, fmt.Errorf("fill the git cache: %w", err)
	}
	return use, nil
}

func (h host) RemoveGitCache(ctx context.Context, repos []domain.Repo) (runner.GitCacheRemoval, error) {
	got, err := h.d.RemoveGitCache(ctx, repos)
	if err != nil {
		return runner.GitCacheRemoval{Gone: got.Gone, Busy: got.Busy}, fmt.Errorf("remove git mirrors: %w", err)
	}
	return runner.GitCacheRemoval{Gone: got.Gone, Busy: got.Busy}, nil
}

func (h host) ListGitCache(ctx context.Context) ([]runner.GitMirror, error) {
	got, err := h.d.ListGitCache(ctx)
	if err != nil {
		return nil, fmt.Errorf("list git mirrors: %w", err)
	}
	out := make([]runner.GitMirror, len(got))
	for i, m := range got {
		out[i] = runner.GitMirror{Row: m.Row, Busy: m.Busy}
	}
	return out, nil
}

func (h host) Down(ctx context.Context, f wire.Fence) error {
	if err := h.d.Down(ctx, keyOf(f)); err != nil {
		return fmt.Errorf("down: %w", err)
	}
	return nil
}

func (h host) List(ctx context.Context) ([]runner.Held, error) {
	tasks, err := h.d.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list: %w", err)
	}
	held := make([]runner.Held, len(tasks))
	for i, t := range tasks {
		held[i].Fence = wire.Fence{Task: string(t.Key.Task), Run: t.Key.Run, Gen: t.Key.Gen}
		for _, c := range t.Containers {
			held[i].Parts = append(held[i].Parts, runner.Part{Name: string(c.Part), Container: c.Name, State: c.State, ExitCode: c.ExitCode})
		}
		for _, p := range t.Missing() {
			held[i].Parts = append(held[i].Parts, runner.Part{Name: string(p), State: runner.Missing})
		}
	}
	return held, nil
}

// clear ends every viewer, which is every hc attach, in the task's desk.
func (h host) clear(ctx context.Context, task string) error {
	if err := h.d.Kill(ctx, domain.TaskID(task), docker.Desk, "^hc attach "); err != nil {
		return fmt.Errorf("clear viewers: %w", err)
	}
	return nil
}

// attach runs argv in the task's desk under a PTY on this host.
func (h host) attach(ctx context.Context, task string, s wire.Size, argv ...string) (runner.TTY, error) {
	t, err := h.d.ExecTTY(ctx, domain.TaskID(task), docker.Desk, s.Cols, s.Rows, argv...)
	if err != nil {
		return nil, fmt.Errorf("attach to the desk: %w", err)
	}
	return tty{t}, nil
}

type tty struct{ *docker.TTY }

func (t tty) Resize(s wire.Size) error {
	if err := t.TTY.Resize(s.Cols, s.Rows); err != nil {
		return fmt.Errorf("tty: %w", err)
	}
	return nil
}

func (h host) connect(ctx context.Context, task string) (io.ReadWriteCloser, error) {
	rwc, err := h.d.Exec(ctx, domain.TaskID(task), docker.Desk, "hc", "connect")
	if err != nil {
		return nil, fmt.Errorf("connect to the desk: %w", err)
	}
	return rwc, nil
}

// sessionName is the herdr-core terminal of a task's harness session in its desk.
const sessionName = "task"

// sessions runs the harness session in herdr-core in the desk. connect opens a fresh stream to the
// desk's herdr-core, and attach runs a command in the desk under a PTY.
type sessions struct {
	connect func(ctx context.Context, task string) (io.ReadWriteCloser, error)
	attach  func(ctx context.Context, task string, s wire.Size, argv ...string) (runner.TTY, error)
	clear   func(ctx context.Context, task string) error
	argv    []string
}

// ClearViewers ends every hc attach in the task's desk.
func (s sessions) ClearViewers(ctx context.Context, task string) error { return s.clear(ctx, task) }

// Attach runs hc attach on the session in the desk, with --observe for a watcher, so herdr-core
// never takes a watcher's keys or size.
func (s sessions) Attach(ctx context.Context, a wire.TermAttach) (runner.TTY, error) {
	argv := []string{"hc", "attach", sessionName, "--history", strconv.Itoa(a.History)}
	if a.Mode == wire.TermObserve {
		argv = append(argv, "--observe")
	}
	return s.attach(ctx, a.Task, wire.Size{Cols: a.Cols, Rows: a.Rows}, argv...)
}

func (s sessions) Screen(ctx context.Context, task string, lines int) (string, error) {
	c, err := s.dial(ctx, task)
	if err != nil {
		return "", err
	}
	defer func() { _ = c.Close() }()
	r, err := c.Read(ctx, sessionName, lines)
	if err != nil {
		return "", fmt.Errorf("read the session of %s: %w", task, err)
	}
	return r.Text, nil
}

func (s sessions) Type(ctx context.Context, task, text string) error {
	c, err := s.dial(ctx, task)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	if err := c.Send(ctx, sessionName, text); err != nil {
		if herdr.IsKind(err, herdr.KindBlocked) {
			err = fmt.Errorf("%w: %w", runner.ErrBlocked, err)
		}
		return fmt.Errorf("type into the session of %s: %w", task, err)
	}
	return nil
}

func (s sessions) dial(ctx context.Context, task string) (*herdr.Conn, error) {
	rwc, err := s.connect(ctx, task)
	if err != nil {
		return nil, err
	}
	c := herdr.Dial(rwc)
	if err := c.Hello(ctx); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("session of %s: %w", task, err)
	}
	return c, nil
}

// Start runs the harness with sessionEnv as its environment. A session already live under
// the name converges: herdr-core refuses the second one as name_taken.
func (s sessions) Start(ctx context.Context, t wire.TaskStart) error {
	c, err := s.dial(ctx, t.Task)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	_, err = c.Run(ctx, herdr.RunReq{
		Argv: s.argv, Name: sessionName, Cwd: "/workspace", NoParent: true,
		Env:    sessionEnv(t),
		Labels: map[string]string{"moor.task": t.Task, "moor.run": strconv.FormatInt(t.Run, 10)},
	})
	if err != nil && !herdr.IsKind(err, herdr.KindNameTaken) {
		return fmt.Errorf("start the session of %s: %w", t.Task, err)
	}
	return nil
}

// sessionEnv is the harness session's environment: the variables the settings give the desk, then the task's prompt
// and the launcher's name, which no setting replaces.
func sessionEnv(t wire.TaskStart) map[string]string {
	env := map[string]string{}
	for _, v := range t.DeskEnv {
		env[v.Name] = v.Value
	}
	env["TASK_PROMPT"] = t.Prompt
	if t.Harness != "" {
		env["MOOR_HARNESS"] = t.Harness
	}
	return env
}

// Watch reports the session now and after every herdr-core event in the desk. A subscribed stream
// answers nothing else, so the state is read on a second one.
func (s sessions) Watch(ctx context.Context, task string, on func(runner.SessionState)) error {
	c, err := s.dial(ctx, task)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	feed, err := s.connect(ctx, task)
	if err != nil {
		return err
	}
	var last *runner.SessionState
	report := func() {
		t, err := c.Get(ctx, sessionName)
		if err != nil {
			return
		}
		if now := stateOf(t); last == nil || *last != now {
			last = &now
			on(now)
		}
	}
	err = herdr.Subscribe(ctx, feed, nil, func([]herdr.Terminal) { report() }, func(herdr.Event) { report() })
	return fmt.Errorf("watch the session of %s: %w", task, err)
}

// stateOf reads the session from its terminal. herdr-core counts a turn each time the agent leaves working, so a status
// cleared after a turn is that turn's end, and an error is one with the agent's reason. Claude Code reports working, with
// a message such as "3 shells still running", after a turn that left background work running, so herdr-core counts no
// turn: that is the end of the turn it will count next.
func stateOf(t herdr.Terminal) runner.SessionState {
	switch {
	case !t.Live():
		return runner.SessionState{State: wire.SessionFinished, Code: t.Code()}
	case t.Status == nil && t.Turn > 0:
		return runner.SessionState{State: wire.SessionIdle, Turn: t.Turn}
	case t.Status == nil:
		return runner.SessionState{State: "live"}
	case t.Status.App == "claude-code" && t.Status.State == wire.SessionWorking && strings.HasSuffix(t.Status.Msg, " still running"):
		return runner.SessionState{State: wire.SessionDone, Turn: t.Turn + 1}
	case t.Status.State == wire.SessionError:
		return runner.SessionState{State: wire.SessionError, Turn: t.Turn, Text: t.Status.Msg}
	}
	return runner.SessionState{State: t.Status.State, Turn: t.Turn}
}
