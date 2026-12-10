package docker

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// WarmSave names the main Box SaveWarm saves under Key. Dir is its work tree below /workspace, and EtcHosts the names it
// gets as it starts again.
type WarmSave struct {
	Key      string
	Box      Key
	Dir      string
	EtcHosts []domain.EtcHost
}

// SaveWarm saves the state of a running task's main Box, whose setup worked, and starts the Box again. It starts from
// what it finds: a Box a save cut short left stopped is started first, a key saved whole is given as it is, and half a
// state is made anew. A save that failed leaves no state, and the Box running.
func (d *Docker) SaveWarm(ctx context.Context, s WarmSave) (domain.WarmState, error) {
	if err := checkTask(s.Box.Task); err != nil {
		return domain.WarmState{}, err
	}
	if err := d.lockWarming(ctx); err != nil {
		return domain.WarmState{}, err
	}
	defer d.warming.Unlock()
	if _, err := d.StartBox(ctx, s.Box, domain.MainBox, s.EtcHosts); err != nil {
		return domain.WarmState{}, err
	}
	image, volume := d.warmNames(s.Key)
	if ws, ok := d.readyWarm(ctx, s.Key, image, volume); ok {
		return ws, nil
	}
	ws, err := d.saveMain(ctx, s, volume)
	if err != nil {
		// A save that failed before the stop took the running Box's keys, which only a start makes again.
		err = errors.Join(err, d.StopBox(ctx, s.Box, domain.MainBox))
	}
	if _, serr := d.StartBox(ctx, s.Box, domain.MainBox, s.EtcHosts); serr != nil {
		err = errors.Join(err, fmt.Errorf("start the Box again: %w", serr))
	}
	if err != nil {
		return domain.WarmState{}, errors.Join(err, d.dropState(ctx, s.Key))
	}
	return ws, nil
}

func (d *Docker) saveMain(ctx context.Context, s WarmSave, volume string) (domain.WarmState, error) {
	// The copy of a save whose runner died outlives it, and holds the volume.
	if _, err := d.run(ctx, "rm", "-f", d.name(s.Box.Task, "kept")); err != nil {
		return domain.WarmState{}, err
	}
	if _, err := d.run(ctx, "volume", "rm", "-f", volume); err != nil {
		return domain.WarmState{}, err
	}
	if err := d.createGolden(ctx, s.Key, volume); err != nil {
		return domain.WarmState{}, err
	}
	b := setBox{d: d, key: s.Box, name: d.name(s.Box.Task, string(Box)), from: Checkout{Dir: s.Dir}, data: d.name(s.Box.Task, volBoxDocker)}
	for _, read := range []struct {
		into *string
		args []string
	}{{&b.commit, []string{"rev-parse", "HEAD"}}, {&b.from.URL, []string{"config", "--get", "remote.origin.url"}}} {
		out, err := d.run(ctx, append([]string{"exec", "-u", BoxUID, b.name, "git", "-C", domain.Tree(s.Dir)}, read.args...)...)
		if err != nil {
			return domain.WarmState{}, err
		}
		*read.into = strings.TrimSpace(out)
	}
	return d.saveBox(ctx, b, s.Key)
}

func (b setBox) copyData(ctx context.Context, golden string) error {
	if b.data == "" {
		return nil
	}
	im, err := b.d.run(ctx, "container", "inspect", "--format", "{{.Config.Image}}", b.name)
	if err != nil {
		return err
	}
	if _, err := b.d.keptRun(ctx, b.key, strings.TrimSpace(im), []string{"-v", b.data + ":/from:ro", "-v", golden + ":/to"}, "cp -a /from/. /to/"); err != nil {
		return fmt.Errorf("save the Box's Docker data: %w", err)
	}
	return nil
}

// ownEnv are the variables the image must not keep: the Box's own, and those the settings gave it, named in BOX_ENV.
func (d *Docker) ownEnv(ctx context.Context, box string) ([]string, error) {
	got, err := d.inspect(ctx, "container", []string{box})
	if err != nil {
		return nil, err
	}
	names := append([]string{"BOX_ENV"}, runtimeEnv...)
	for _, c := range got {
		for _, kv := range c.Config.Env {
			if set, ok := strings.CutPrefix(kv, "BOX_ENV="); ok {
				names = append(names, strings.Fields(set)...)
			}
		}
	}
	return names, nil
}

// dropState removes the state of key even when ctx has ended, as one that is not offered must not stay.
func (d *Docker) dropState(ctx context.Context, key string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupWait)
	defer cancel()
	d.tidy.Lock()
	defer d.tidy.Unlock()
	_, busy, err := d.removeWarmState(ctx, key)
	if busy {
		err = errors.New("a Box uses it")
	}
	if err != nil {
		return fmt.Errorf("remove the state %s: %w", key, err)
	}
	return nil
}

type WarmChecked struct{ Output, SetupFailed string }

// CheckWarm runs the setup line as a later task does: in a Box made from the state saved under b.Key, on a checkout of
// its own, beside the task's Boxes and through the task's egress policy. It removes that Box, and the state too unless
// setup worked. A check whose ctx ended keeps the state, to be checked again.
func (d *Docker) CheckWarm(ctx context.Context, b WarmBuild) (WarmChecked, error) {
	if err := checkTask(b.Task); err != nil {
		return WarmChecked{}, err
	}
	if err := d.lockWarming(ctx); err != nil {
		return WarmChecked{}, err
	}
	defer d.warming.Unlock()
	image, volume := d.warmNames(b.Key)
	ws, ok := d.readyWarm(ctx, b.Key, image, volume)
	if !ok {
		return WarmChecked{}, errors.Join(ctx.Err(), fmt.Errorf("docker: the saved state %s is not on this machine", b.Key))
	}
	bd := d.builder()
	if _, err := bd.clear(ctx); err != nil {
		return WarmChecked{}, err
	}
	out, err := bd.check(ctx, b, ws, d)
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupWait)
	defer cancel()
	_, cerr := bd.clear(cctx)
	err = errors.Join(err, cerr)
	if ctx.Err() != nil {
		return WarmChecked{}, errors.Join(ctx.Err(), err)
	}
	if err != nil || out.SetupFailed != "" {
		err = errors.Join(err, d.dropState(ctx, b.Key))
	}
	return out, err
}

func (d *Docker) check(ctx context.Context, b WarmBuild, ws domain.WarmState, owner *Docker) (WarmChecked, error) {
	key := Key{Task: b.Task, Run: 1, Gen: 1}
	s := Spec{Key: key, Portal: b.Portal, BoxToken: b.BoxToken, Images: b.Images, BoxEnv: b.BoxEnv, EtcHosts: b.EtcHosts, Warm: &ws, boxOnly: true}
	if err := d.Up(ctx, s); err != nil {
		return WarmChecked{}, fmt.Errorf("start a Box from the saved state: %w", err)
	}
	if _, err := d.checkoutBuild(ctx, key, b, owner); err != nil {
		return WarmChecked{}, fmt.Errorf("check out beside the saved state: %w", err)
	}
	out, err := d.SetupIn(ctx, b.Task, domain.MainBox, b.Checkout.Dir, b.Setup, nil)
	if err != nil {
		return WarmChecked{SetupFailed: err.Error()}, nil
	}
	return WarmChecked{Output: out}, nil
}
