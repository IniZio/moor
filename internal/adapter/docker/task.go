package docker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// Up makes the host match s and waits until every part answers. It reads what exists and changes
// only what differs: a missing or stopped part is created again, and a Box of another key is
// replaced with its volumes, keeping the desk and its volume. A key older than the host's is refused.
// A failed Up removes the containers, networks and volumes it made, leaving what the task held before it. A removal
// that fails is reported with the failure and not tried again. With Revive, Up makes and removes nothing: it starts each
// part that is not running as it was, and fails naming each part that is gone or will not start.
func (d *Docker) Up(ctx context.Context, s Spec) error {
	if err := checkTask(s.Key.Task); err != nil {
		return err
	}
	if s.Revive {
		return d.revive(ctx, s)
	}
	before, err := d.objectNames(ctx, s.Key.Task)
	if err != nil {
		return err
	}
	upErr := d.up(ctx, s)
	if upErr == nil {
		return nil
	}
	// The start may have failed because its context ended, and what it made must go all the same.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), goneWait)
	defer cancel()
	if err := d.removeMadeSince(ctx, s.Key.Task, before); err != nil {
		return errors.Join(upErr, fmt.Errorf("remove what the failed start made: %w", err))
	}
	return upErr
}

// objectKinds are the objects of a task in the order they are removed: a network or volume in use cannot go.
var objectKinds = []struct{ kind, ls, format string }{
	{"container", "ps -a", "{{.Names}}"},
	{"network", "network ls", "{{.Name}}"},
	{"volume", "volume ls", "{{.Name}}"},
}

func (d *Docker) objectNames(ctx context.Context, t domain.TaskID) (map[string][]string, error) {
	out := map[string][]string{}
	for _, k := range objectKinds {
		names, err := d.lines(ctx, append(append(strings.Fields(k.ls), "--format", k.format), d.taskFilter(t)...)...)
		if err != nil {
			return nil, err
		}
		out[k.kind] = names
	}
	return out, nil
}

func (d *Docker) removeMadeSince(ctx context.Context, t domain.TaskID, before map[string][]string) error {
	now, err := d.objectNames(ctx, t)
	if err != nil {
		return err
	}
	for _, k := range objectKinds {
		made := slices.DeleteFunc(now[k.kind], func(n string) bool { return slices.Contains(before[k.kind], n) })
		if err := d.remove(ctx, k.kind, made); err != nil {
			return err
		}
	}
	return nil
}

func (d *Docker) up(ctx context.Context, s Spec) error {
	if s.Fresh {
		s.Warm = nil
	}
	if s.Warm != nil {
		s.Images.Box = s.Warm.Image
	}
	s.Images = s.Images.or(d.cfg.Images)
	if err := checkSpec(s); err != nil {
		return err
	}
	have, err := d.taskContainers(ctx, s.Key.Task)
	if err != nil {
		return err
	}
	if cur, ok := newest(have); ok && cur.Newer(s.Key) {
		return fmt.Errorf("%w: up %+v, the host has %+v", ErrStale, s.Key, cur)
	}
	s = s.joining(have)
	l, err := d.converge(ctx, s, staleParts(s.parts(), s.Key, have))
	if err != nil {
		return err
	}
	return d.waitReady(ctx, l)
}

func (d *Docker) revive(ctx context.Context, s Spec) error {
	have, err := d.taskContainers(ctx, s.Key.Task)
	if err != nil {
		return err
	}
	if cur, ok := newest(have); ok && cur.Newer(s.Key) {
		return fmt.Errorf("%w: revive %+v, the host has %+v", ErrStale, s.Key, cur)
	}
	s = s.joining(have)
	var down []Container
	var gone []string
	for _, p := range s.parts() {
		i := slices.IndexFunc(have, func(c Container) bool { return c.Part == p })
		switch {
		case i < 0:
			gone = append(gone, "the "+string(p)+" container is gone")
		case !have[i].Running:
			down = append(down, have[i])
		}
	}
	if len(gone) > 0 {
		return errors.New(strings.Join(gone, ", "))
	}
	for _, c := range down {
		if _, err := d.run(ctx, "start", c.Name); err != nil {
			return fmt.Errorf("the %s container would not start: %w", c.Part, err)
		}
	}
	return d.waitReady(ctx, layout{spec: s})
}

// converge makes the networks and replaces the stale parts, doing at the same time what needs nothing from each other: the
// networks, the images and the volumes first; the volumes' setup after the images and the volumes; then the parts, see
// partSteps. It gives the layout of the networks.
func (d *Docker) converge(ctx context.Context, s Spec, stale []Part) (layout, error) {
	if len(stale) == 0 {
		return d.ensureNetworks(ctx, s)
	}
	var l layout
	steps := []step{
		{name: "networks", run: func(ctx context.Context) (err error) {
			l, err = d.ensureNetworks(ctx, s)
			return err
		}},
		{name: "images", run: func(ctx context.Context) error { return d.pull(ctx, s, stale) }},
		{name: "volumes", run: func(ctx context.Context) error { return d.ensureVolumes(ctx, s.Key, s.volumes()) }},
		{name: "setup", needs: []string{"images", "volumes"}, run: func(ctx context.Context) error { return d.initVolumes(ctx, s) }},
	}
	if err := runSteps(ctx, append(steps, d.partSteps(s, stale, &l)...)); err != nil {
		return l, err
	}
	s.note(domain.PhaseStarted, "")
	return l, nil
}

// pull fetches the images the stale parts and the volume setup need, so a failed pull names its image and reason.
func (d *Docker) pull(ctx context.Context, s Spec, stale []Part) error {
	if err := d.haveWarm(ctx, s.Warm); err != nil {
		return err
	}
	want := []string{s.Images.Box}
	for _, p := range stale {
		if im := imageOf(s.Images, p); !slices.Contains(want, im) {
			want = append(want, im)
		}
	}
	for _, im := range want {
		if err := d.ensureImage(ctx, im, s.note); err != nil {
			return err
		}
	}
	return nil
}

// Pull makes each image of im present on the host, the ones im leaves empty being the adapter's own. It tells
// nothing, since no task waits on it, and goes on after a failed image so that one bad name holds back no other. A
// task that starts while it pulls waits on the same pull.
func (d *Docker) Pull(ctx context.Context, im Images) error {
	d.noteOffered(im)
	im = im.or(d.cfg.Images)
	var errs []error
	var done []string
	for _, name := range []string{im.Box, im.Desk, im.Relay, im.Proxy} {
		if name == "" || slices.Contains(done, name) {
			continue
		}
		done = append(done, name)
		errs = append(errs, d.ensureImage(ctx, name, nil))
	}
	return errors.Join(errs...)
}

// BoxContent hashes the Box image's config and layer ids: the same for every tag of one image, unlike its id, which a
// release's attestations change.
func (d *Docker) BoxContent(ctx context.Context, im Images) (string, error) {
	out, err := d.run(ctx, "image", "inspect", "--format", "{{json .Config}}{{json .RootFS}}", im.or(d.cfg.Images).Box)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(out))
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

const labelHarness = "moor.harness"

type Started struct{ BoxImage, Harness string }

func (d *Docker) StartedOn(ctx context.Context, im Images, harness string) (Started, error) {
	im = im.or(d.cfg.Images)
	got, err := d.inspect(ctx, "image", []string{im.Box, im.Desk})
	if err != nil {
		return Started{}, err
	}
	if len(got) != 2 {
		return Started{}, fmt.Errorf("docker image inspect gave %d images, want the Box's and the desk's", len(got))
	}
	labels := got[1].Config.Labels
	if harness == "" {
		harness = labels[labelHarness]
	}
	if v := labels[labelHarness+"."+harness+".version"]; v != "" && harness != "" {
		harness += " " + v
	}
	return Started{BoxImage: got[0].ID, Harness: harness}, nil
}

// ensureImage returns once im is on the host. A missing image is pulled, and told is called when its pull begins and
// again with the time it took, so a person waiting on the start sees the wait as it starts.
func (d *Docker) ensureImage(ctx context.Context, im string, told func(phase, detail string)) error {
	if d.haveImage(ctx, im) {
		return nil
	}
	began := time.Now()
	if told != nil {
		told(domain.PhasePulling, im)
	}
	if err := d.pullShared(ctx, im); err != nil {
		return fmt.Errorf("pull %s: %w", im, err)
	}
	if told != nil {
		told(domain.PhasePulled, im+" in "+time.Since(began).Round(100*time.Millisecond).String())
	}
	return nil
}

// flight is a pull under way. Its err is read after done is closed.
type flight struct {
	done chan struct{}
	err  error
}

// pullShared waits for the pull of im, starting it when none is under way. The pull outlives the caller that began
// it, so that caller leaving, as a cancelled start does, leaves the others waiting on it with their image. A new pull
// looks for im first, since a pull that ended after the caller looked may have brought it.
func (d *Docker) pullShared(ctx context.Context, im string) error {
	d.mu.Lock()
	f, ok := d.flights[im]
	if !ok {
		f = &flight{done: make(chan struct{})}
		d.flights[im] = f
		pullCtx := context.WithoutCancel(ctx)
		go func() {
			if !d.haveImage(pullCtx, im) {
				_, f.err = d.run(pullCtx, "pull", "--quiet", im)
			}
			d.mu.Lock()
			delete(d.flights, im)
			d.mu.Unlock()
			close(f.done)
		}()
	}
	d.mu.Unlock()
	select {
	case <-f.done:
		return f.err
	case <-ctx.Done():
		return fmt.Errorf("wait for the pull: %w", context.Cause(ctx))
	}
}

func (d *Docker) haveImage(ctx context.Context, im string) bool {
	_, err := d.run(ctx, "image", "inspect", "--format", "{{.Id}}", im)
	return err == nil
}

func staleParts(want []Part, k Key, have []Container) []Part {
	var stale []Part
	for _, p := range want {
		i := slices.IndexFunc(have, func(c Container) bool { return c.Part == p })
		if i < 0 || !have[i].Running || (isBox(p) && have[i].Key != k) {
			stale = append(stale, p)
		}
	}
	return stale
}

// clearPart removes the part, and for the Box also its volumes of another generation, and gives the layout the part is
// created with.
func (d *Docker) clearPart(ctx context.Context, l layout, p Part) (layout, error) {
	if _, err := d.run(ctx, "rm", "-f", d.name(l.spec.Key.Task, string(p))); err != nil {
		return l, err
	}
	if isBox(p) {
		return d.prepareBox(ctx, l)
	}
	return l, nil
}

// prepareBox gives l what the Box it names is created with, and makes that Box's volumes.
func (d *Docker) prepareBox(ctx context.Context, l layout) (layout, error) {
	var err error
	if l.boxIP, err = d.boxAddr(ctx, l, l.spec.box()); err != nil {
		return l, err
	}
	if l.boxMemory, err = d.boxMemory(ctx); err != nil {
		return l, err
	}
	if err := d.dropBoxVolumes(ctx, l.spec.Key, l.spec.box()); err != nil {
		return l, err
	}
	if l.golden, err = d.sharedData(ctx, l); err != nil {
		return l, err
	}
	return l, d.ensureVolumes(ctx, l.spec.Key, l.spec.boxVolumes())
}

// Recreate replaces the Box of a task that is up with one of s.Key, a later generation. The desk,
// the proxies and the shared volumes stay.
func (d *Docker) Recreate(ctx context.Context, s Spec) error {
	have, err := d.taskContainers(ctx, s.Key.Task)
	if err != nil {
		return err
	}
	if len(have) == 0 {
		return fmt.Errorf("%w: %s", ErrNotUp, s.Key.Task)
	}
	return d.Up(ctx, s)
}

// Down removes every container, network and volume of the task. Nothing left is not an error, and neither is a
// container another removal is already taking away: Down waits for it to go, then removes the rest.
func (d *Docker) Down(ctx context.Context, k Key) error {
	if err := checkTask(k.Task); err != nil {
		return err
	}
	have, err := d.taskContainers(ctx, k.Task)
	if err != nil {
		return err
	}
	if cur, ok := newest(have); ok && cur.Newer(k) {
		return fmt.Errorf("%w: down %+v, the host has %+v", ErrStale, k, cur)
	}
	if err := d.removeContainers(ctx, k.Task, have); err != nil {
		return err
	}
	if err := d.removeTaskObjects(ctx, "network", k.Task); err != nil {
		return err
	}
	return d.removeTaskObjects(ctx, "volume", k.Task)
}

// removeContainers removes the task's containers, waiting out a removal of them already in progress.
func (d *Docker) removeContainers(ctx context.Context, t domain.TaskID, have []Container) error {
	if err := d.unpauseAll(ctx, have); err != nil {
		return err
	}
	names := make([]string, len(have))
	for i, c := range have {
		names[i] = c.Name
	}
	err := d.remove(ctx, "container", names)
	if err == nil || !removing(err) {
		return err
	}
	return d.awaitGone(ctx, t)
}

const goneWait = 2 * time.Minute

func (d *Docker) awaitGone(ctx context.Context, t domain.TaskID) error {
	ctx, cancel := context.WithTimeout(ctx, goneWait)
	defer cancel()
	for {
		have, err := d.taskContainers(ctx, t)
		if err != nil {
			return err
		}
		if len(have) == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for the containers of %s to be removed: %w", t, context.Cause(ctx))
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (d *Docker) removeTaskObjects(ctx context.Context, kind string, t domain.TaskID) error {
	objs, err := d.taskObjects(ctx, kind, t)
	if err != nil {
		return err
	}
	names := make([]string, len(objs))
	for i, o := range objs {
		names[i] = o.Name
	}
	return d.remove(ctx, kind, names)
}

// List finds every task of this prefix on the host by label, so a restarted runner re-adopts them. A task that holds
// networks and no container, as a start cut short between them leaves, is listed with none, so it can be released.
func (d *Docker) List(ctx context.Context) ([]Task, error) {
	cs, err := d.containers(ctx)
	if err != nil {
		return nil, err
	}
	nets, err := d.networkKeys(ctx)
	if err != nil {
		return nil, err
	}
	tasks := tasksOf(cs)
	for _, k := range nets {
		i := slices.IndexFunc(tasks, func(t Task) bool { return t.Key.Task == k.Task })
		switch {
		case i < 0:
			tasks = append(tasks, Task{Key: k})
		case len(tasks[i].Containers) == 0 && k.Newer(tasks[i].Key):
			tasks[i].Key = k
		}
	}
	slices.SortFunc(tasks, func(a, b Task) int { return strings.Compare(string(a.Key.Task), string(b.Key.Task)) })
	return tasks, nil
}

// networkKeys reads the key of each task network from its labels in one listing, with no inspect, as List runs on
// every tick of the portal.
func (d *Docker) networkKeys(ctx context.Context) ([]Key, error) {
	format := fmt.Sprintf("{{.Label %q}},{{.Label %q}},{{.Label %q}},{{.Label %q}}", labelTask, labelRun, labelGen, labelPart)
	rows, err := d.lines(ctx, "network", "ls", "--filter", "label="+labelProduct+"="+d.cfg.Prefix, "--format", format)
	if err != nil {
		return nil, err
	}
	var keys []Key
	for _, r := range rows {
		f := strings.Split(r, ",")
		if len(f) != 4 || f[0] == "" || !strings.HasPrefix(f[3], "net-") {
			continue
		}
		keys = append(keys, keyOf(map[string]string{labelTask: f[0], labelRun: f[1], labelGen: f[2]}))
	}
	return keys, nil
}

// tasksOf groups the parts by task. The one-shot containers a start runs under the task's labels are left out of the
// parts, but a task with only those left is listed with none, so a stop that raced its start is sent again.
func tasksOf(cs []Container) []Task {
	byTask, all := map[domain.TaskID][]Container{}, map[domain.TaskID][]Container{}
	for _, c := range cs {
		all[c.Key.Task] = append(all[c.Key.Task], c)
		if slices.Contains(deskParts, c.Part) || isBox(c.Part) {
			byTask[c.Key.Task] = append(byTask[c.Key.Task], c)
		}
	}
	tasks := make([]Task, 0, len(all))
	for id, every := range all {
		group := byTask[id]
		slices.SortFunc(group, func(a, b Container) int { return strings.Compare(a.Name, b.Name) })
		k, _ := newest(every)
		tasks = append(tasks, Task{Key: k, Containers: group})
	}
	slices.SortFunc(tasks, func(a, b Task) int { return strings.Compare(string(a.Key.Task), string(b.Key.Task)) })
	return tasks
}
