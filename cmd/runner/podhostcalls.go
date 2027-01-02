package main

import (
	"context"
	"io"
	"syscall"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// on is the Docker adapter of the pod task runs in.
func (p *podHost) on(ctx context.Context, task string) (podDocker, error) {
	return p.docker(ctx, p.route(task))
}

func (p *podHost) Checkout(ctx context.Context, c runner.Checkout) (runner.CheckedOut, error) {
	task := c.Task
	if c.Reader != nil && task == "" {
		task = c.Reader.Fence.Task
	}
	d, err := p.on(ctx, task)
	if err != nil {
		return runner.CheckedOut{}, err
	}
	v, err := d.Checkout(ctx, c)
	return v, inPod(err)
}

// FillGitCache uses no mirror: pods keep none.
func (p *podHost) FillGitCache(context.Context, runner.GitCacheFill) (domain.GitCacheUse, error) {
	return domain.NewGitCacheNotUsed("pods keep no git mirror"), nil
}

func (p *podHost) RemoveGitCache(context.Context, []domain.Repo) (runner.GitCacheRemoval, error) {
	return runner.GitCacheRemoval{}, nil
}

func (p *podHost) ListGitCache(context.Context) ([]runner.GitMirror, error) { return nil, nil }

func (p *podHost) Place(ctx context.Context, pl runner.Place) (string, error) {
	d, err := p.on(ctx, pl.Fence.Task)
	if err != nil {
		return "", err
	}
	v, err := d.Place(ctx, pl)
	return v, inPod(err)
}

func (p *podHost) Setup(ctx context.Context, s runner.Setup, tail func(output string)) (runner.SetupDone, error) {
	d, err := p.on(ctx, s.Task)
	if err != nil {
		return runner.SetupDone{}, err
	}
	v, err := d.Setup(ctx, s, tail)
	return v, inPod(err)
}

func (p *podHost) StartExec(ctx context.Context, task string, box domain.BoxName, dir, command, token string) (int, error) {
	d, err := p.on(ctx, task)
	if err != nil {
		return 0, err
	}
	v, err := d.StartExec(ctx, task, box, dir, command, token)
	return v, inPod(err)
}

func (p *podHost) LookExec(ctx context.Context, task string, box domain.BoxName, n int) (runner.ExecLook, error) {
	d, err := p.on(ctx, task)
	if err != nil {
		return runner.ExecLook{}, err
	}
	v, err := d.LookExec(ctx, task, box, n)
	return v, inPod(err)
}

func (p *podHost) LookExecs(ctx context.Context, task string, box domain.BoxName, only ...int) (map[int]runner.ExecLook, error) {
	d, err := p.on(ctx, task)
	if err != nil {
		return nil, err
	}
	v, err := d.LookExecs(ctx, task, box, only...)
	return v, inPod(err)
}

func (p *podHost) ReadExec(ctx context.Context, task string, box domain.BoxName, n int, off, size int64) (string, error) {
	d, err := p.on(ctx, task)
	if err != nil {
		return "", err
	}
	v, err := d.ReadExec(ctx, task, box, n, off, size)
	return v, inPod(err)
}

func (p *podHost) ShareFiles(ctx context.Context, task, path string) (wire.ResultScanned, error) {
	d, err := p.on(ctx, task)
	if err != nil {
		return wire.ResultScanned{}, err
	}
	v, err := d.ShareFiles(ctx, task, path)
	return v, inPod(err)
}

func (p *podHost) OpenShare(ctx context.Context, task, path string) (io.ReadCloser, error) {
	d, err := p.on(ctx, task)
	if err != nil {
		return nil, err
	}
	v, err := d.OpenShare(ctx, task, path)
	return v, inPod(err)
}

func (p *podHost) ClearShare(ctx context.Context, task string) error {
	d, err := p.on(ctx, task)
	if err != nil {
		return err
	}
	return inPod(d.ClearShare(ctx, task))
}

func (p *podHost) DeskFiles(ctx context.Context, task, dir, pattern string) ([]wire.SharedFile, error) {
	d, err := p.on(ctx, task)
	if err != nil {
		return nil, err
	}
	v, err := d.DeskFiles(ctx, task, dir, pattern)
	return v, inPod(err)
}

func (p *podHost) OpenDesk(ctx context.Context, task, dir, path string) (io.ReadCloser, error) {
	d, err := p.on(ctx, task)
	if err != nil {
		return nil, err
	}
	v, err := d.OpenDesk(ctx, task, dir, path)
	return v, inPod(err)
}

func (p *podHost) PutDesk(ctx context.Context, task, dir, path string, body []byte) error {
	d, err := p.on(ctx, task)
	if err != nil {
		return err
	}
	return inPod(d.PutDesk(ctx, task, dir, path, body))
}

func (p *podHost) SignalExec(ctx context.Context, task string, box domain.BoxName, n int, sig syscall.Signal) error {
	d, err := p.on(ctx, task)
	if err != nil {
		return err
	}
	return inPod(d.SignalExec(ctx, task, box, n, sig))
}

func (p *podHost) Shell(ctx context.Context, task string, box domain.BoxName, s wire.Size) (runner.TTY, error) {
	d, err := p.on(ctx, task)
	if err != nil {
		return nil, err
	}
	v, err := d.Shell(ctx, task, box, s)
	return v, inPod(err)
}

func (p *podHost) Screen(ctx context.Context, task string, box domain.BoxName, steer bool) (io.ReadWriteCloser, error) {
	d, err := p.on(ctx, task)
	if err != nil {
		return nil, err
	}
	v, err := d.Screen(ctx, task, box, steer)
	return v, inPod(err)
}

func (p *podHost) SSH(ctx context.Context, task string, box domain.BoxName, key string, resume bool) (io.ReadWriteCloser, error) {
	d, err := p.on(ctx, task)
	if err != nil {
		return nil, err
	}
	v, err := d.SSH(ctx, task, box, key, resume)
	return v, inPod(err)
}

// Pull leaves images to each pod's dockerd, which pulls them at Up.
func (p *podHost) Pull(context.Context, wire.Images) error { return nil }

// BoxContent is unknown to a host whose images live in each task's pod.
func (p *podHost) BoxContent(context.Context, wire.Images) (string, error) { return "", nil }

// RemoveOldImages removes nothing: a pod's images go with its volume claim.
func (p *podHost) RemoveOldImages(context.Context, wire.Images, []string) ([]runner.RemovedImage, error) {
	return nil, nil
}

// StartedOn is unknown to a host whose images live in each task's pod.
func (p *podHost) StartedOn(context.Context, wire.Images, string) (runner.StartedOn, error) {
	return runner.StartedOn{}, nil
}

func (p *podHost) Usage(ctx context.Context, task, harness string) (*domain.Usage, error) {
	d, err := p.on(ctx, task)
	if err != nil {
		return nil, err
	}
	v, err := d.Usage(ctx, task, harness)
	return v, inPod(err)
}

// Transcript reads the log in the task's pod, opening the pod's forward at the first read.
func (p *podHost) Transcript(task, harness string) runner.TranscriptTail {
	return &podTail{p: p, task: task, harness: harness}
}

type podTail struct {
	p             *podHost
	task, harness string
	tail          runner.TranscriptTail
	none          bool
}

func (t *podTail) Next(ctx context.Context) ([]domain.TranscriptRow, error) {
	if t.none {
		return nil, nil
	}
	if t.tail == nil {
		d, err := t.p.on(ctx, t.task)
		if err != nil {
			return nil, err
		}
		if t.tail = d.Transcript(t.task, t.harness); t.tail == nil {
			t.none = true
			return nil, nil
		}
	}
	v, err := t.tail.Next(ctx)
	return v, inPod(err)
}

func (p *podHost) BuildWarm(context.Context, runner.WarmBuild) (runner.WarmBuilt, error) {
	return runner.WarmBuilt{}, errNoWarm
}

func (p *podHost) SaveWarm(context.Context, wire.WarmSave) (wire.WarmState, error) {
	return wire.WarmState{}, errNoWarm
}

func (p *podHost) CheckWarm(context.Context, runner.WarmCheck) (wire.WarmCheckReply, error) {
	return wire.WarmCheckReply{}, errNoWarm
}

// RemoveWarm removes nothing: pods keep no warm state.
func (p *podHost) RemoveWarm(context.Context, []string) (wire.WarmRemoveReply, error) {
	return wire.WarmRemoveReply{}, nil
}

// RemoveUnrecorded removes nothing, as RemoveWarm above: pods keep no warm state.
func (p *podHost) RemoveUnrecorded(context.Context, []string) ([]wire.WarmGone, error) {
	return nil, nil
}

func (p *podHost) Resumed(ctx context.Context, f wire.Fence) (int, error) {
	d, err := p.on(ctx, f.Task)
	if err != nil {
		return 0, err
	}
	v, err := d.Resumed(ctx, f)
	return v, inPod(err)
}

func (p *podHost) connect(ctx context.Context, task string) (io.ReadWriteCloser, error) {
	d, err := p.on(ctx, task)
	if err != nil {
		return nil, err
	}
	v, err := d.connect(ctx, task)
	return v, inPod(err)
}

func (p *podHost) attach(ctx context.Context, task string, s wire.Size, argv ...string) (runner.TTY, error) {
	d, err := p.on(ctx, task)
	if err != nil {
		return nil, err
	}
	v, err := d.attach(ctx, task, s, argv...)
	return v, inPod(err)
}

func (p *podHost) clear(ctx context.Context, task string) error {
	d, err := p.on(ctx, task)
	if err != nil {
		return err
	}
	return inPod(d.clear(ctx, task))
}
