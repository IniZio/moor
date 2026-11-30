package docker

import (
	"context"
	"fmt"
	"slices"
)

// StopBox stops the task's Box container, which ends its processes and its inner Docker and keeps its filesystem and
// volumes. A Box that is not running, or a task the host does not have, is left as it is.
func (d *Docker) StopBox(ctx context.Context, k Key) error {
	c, ok, err := d.box(ctx, k)
	if err != nil || !ok || !c.Running {
		return err
	}
	_, err = d.run(ctx, "stop", c.Name)
	return err
}

// StartBox starts a stopped Box and returns once it answers exec as Up's probe asks, true when it was stopped.
func (d *Docker) StartBox(ctx context.Context, k Key) (bool, error) {
	c, ok, err := d.box(ctx, k)
	switch {
	case err != nil:
		return false, err
	case !ok:
		return false, fmt.Errorf("%w: %s has no Box", ErrNotUp, k.Task)
	case c.Running:
		return false, nil
	}
	if _, err := d.run(ctx, "start", c.Name); err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	return true, d.waitPart(ctx, c.Name, probe(Box))
}

func (d *Docker) box(ctx context.Context, k Key) (Container, bool, error) {
	if err := checkTask(k.Task); err != nil {
		return Container{}, false, err
	}
	have, err := d.taskContainers(ctx, k.Task)
	if err != nil {
		return Container{}, false, err
	}
	if cur, ok := newest(have); ok && cur.Newer(k) {
		return Container{}, false, fmt.Errorf("%w: the Box of %+v, the host has %+v", ErrStale, k, cur)
	}
	i := slices.IndexFunc(have, func(c Container) bool { return c.Part == Box })
	if i < 0 {
		return Container{}, false, nil
	}
	return have[i], true, nil
}
