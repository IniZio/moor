package docker

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// WarmGone is a warm state RemoveWarm took off the host, with the bytes Docker gave for its image and its volume.
type WarmGone struct {
	Key, Image, Volume      string
	ImageBytes, VolumeBytes int64
}

// WarmRemoval is what RemoveWarm did. Busy are the keys a container still uses, left whole. Failed are the keys whose
// removal failed, left for the next pass. Leftovers name the objects of builds that died, as "kind name".
type WarmRemoval struct {
	Gone      []WarmGone
	Busy      []string
	Failed    []string
	Leftovers []string
}

// RemoveWarm removes the warm state of each key: its image and its golden volume, found by the key and product labels
// and never by name. A state a container, running or stopped, was made from or mounts is left whole and named in Busy.
// Nothing is forced and nothing is pruned. A key the host has no state for is skipped. It then removes what a build
// that died left, unless a build runs now. A failed removal is joined into the error and the others go on.
func (d *Docker) RemoveWarm(ctx context.Context, keys []string) (WarmRemoval, error) {
	d.tidy.Lock()
	defer d.tidy.Unlock()
	var out WarmRemoval
	var errs []error
	for _, key := range keys {
		g, busy, err := d.removeWarmState(ctx, key)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("remove the warm state %s: %w", key, err))
			out.Failed = append(out.Failed, key)
		case busy:
			out.Busy = append(out.Busy, key)
		case g.Image != "" || g.Volume != "":
			out.Gone = append(out.Gone, g)
		}
	}
	left, half, err := d.removeLeftovers(ctx)
	out.Leftovers, out.Gone = left, append(out.Gone, half...)
	return out, errors.Join(append(errs, err)...)
}

// RemoveUnrecorded removes the warm state of every key not in known, image and golden volume, once each of its objects
// was made before before and no container, running or stopped, uses it. It does nothing while a build or a save runs,
// since the objects it makes have no row yet. A repeat removes nothing more.
func (d *Docker) RemoveUnrecorded(ctx context.Context, known []string, before time.Time) ([]WarmGone, error) {
	d.tidy.Lock()
	defer d.tidy.Unlock()
	if !d.warming.TryLock() {
		return nil, nil
	}
	defer d.warming.Unlock()
	byKey, err := d.warmObjects(ctx)
	if err != nil {
		return nil, err
	}
	var out []WarmGone
	var errs []error
	for _, key := range slices.Sorted(maps.Keys(byKey)) {
		if slices.Contains(known, key) || !byKey[key].madeBefore(before) {
			continue
		}
		switch g, _, err := d.removeWarmState(ctx, key); {
		case err != nil:
			errs = append(errs, fmt.Errorf("remove the unrecorded warm state %s: %w", key, err))
		case g.Image != "" || g.Volume != "":
			out = append(out, g)
		}
	}
	return out, errors.Join(errs...)
}

func (d *Docker) warmFilters(key string) []string {
	return []string{"--filter", "label=" + labelProduct + "=" + d.cfg.Prefix, "--filter", "label=" + labelWarm + "=" + key}
}

func (d *Docker) removeWarmState(ctx context.Context, key string) (g WarmGone, busy bool, err error) {
	images, err := d.lines(ctx, append([]string{"image", "ls", "--format", "{{.Repository}}:{{.Tag}}"}, d.warmFilters(key)...)...)
	if err != nil {
		return g, false, err
	}
	images = slices.DeleteFunc(images, func(ref string) bool { return strings.Contains(ref, "<none>") })
	volumes, err := d.lines(ctx, append([]string{"volume", "ls", "-q"}, d.warmFilters(key)...)...)
	if err != nil || len(images)+len(volumes) == 0 {
		return g, false, err
	}
	if busy, err = d.warmInUse(ctx, images, volumes); err != nil || busy {
		return g, busy, err
	}
	g = WarmGone{Key: key}
	if len(images) > 0 {
		g.Image = images[0]
		g.ImageBytes = d.imageBytes(ctx, images[0])
	}
	if len(volumes) > 0 {
		g.Volume = volumes[0]
		g.VolumeBytes = d.volumeBytes(ctx, images, volumes[0])
	}
	if err := d.remove(ctx, "image", images); err != nil {
		return g, false, err
	}
	return g, false, d.remove(ctx, "volume", volumes)
}

// warmInUse says whether a container, stopped ones too, is made from one of the images or its descendants, or mounts
// one of the volumes, or a Box's Docker volume links into one. A stopped Box of a kept task can be steered, so it counts.
func (d *Docker) warmInUse(ctx context.Context, images, volumes []string) (bool, error) {
	var filters [][]string
	for _, im := range images {
		filters = append(filters, []string{"ancestor=" + im})
	}
	for _, v := range volumes {
		filters = append(filters, []string{"volume=" + v})
	}
	for _, f := range filters {
		ids, err := d.lines(ctx, "ps", "-a", "-q", "--filter", f[0])
		if err != nil || len(ids) > 0 {
			return len(ids) > 0, err
		}
	}
	for _, v := range volumes {
		if shared, err := d.goldenShared(ctx, v); err != nil || shared {
			return shared, err
		}
	}
	return false, nil
}

func (d *Docker) imageBytes(ctx context.Context, ref string) int64 {
	out, err := d.run(ctx, "image", "inspect", "--format", "{{.Size}}", ref)
	n, _ := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// volumeBytes sums the volume's files with du in a throwaway container of the warm image. Docker lists a volume's size
// only through a scan of the whole host, which takes minutes. Zero when it cannot be read.
func (d *Docker) volumeBytes(ctx context.Context, images []string, volume string) int64 {
	if len(images) == 0 {
		return 0
	}
	name := d.cfg.Prefix + "-wsize"
	if _, err := d.run(ctx, "rm", "-f", name); err != nil {
		return 0
	}
	out, err := d.run(ctx, "run", "--rm", "--name", name, "--network", "none", "--user", "root", "--entrypoint", "du",
		"-v", volume+":/v:ro", images[0], "-sb", "/v")
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseInt(strings.Fields(out + " ")[0], 10, 64)
	return n
}

// removeLeftovers clears what a warm build that died left: the build Box and its network and volumes, and a warm state
// with only one of its two objects. It does nothing while a build runs, since that build's objects look the same.
func (d *Docker) removeLeftovers(ctx context.Context) ([]string, []WarmGone, error) {
	if !d.warming.TryLock() {
		return nil, nil, nil
	}
	defer d.warming.Unlock()
	left, err := d.builder().clear(ctx)
	half, gone, herr := d.removeHalfStates(ctx)
	return append(left, half...), gone, errors.Join(err, herr)
}

// warmHalf is a warm state's image and golden volume, either possibly missing, with when Docker made each.
type warmHalf struct {
	image, volume     string
	imageAt, volumeAt time.Time
}

// madeBefore says whether each of the state's objects was made before t. One whose time Docker gave in no form known
// here counts as new.
func (h *warmHalf) madeBefore(t time.Time) bool {
	for _, o := range []struct {
		name string
		at   time.Time
	}{{h.image, h.imageAt}, {h.volume, h.volumeAt}} {
		if o.name != "" && (o.at.IsZero() || !o.at.Before(t)) {
			return false
		}
	}
	return h.image != "" || h.volume != ""
}

func createdAt(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

func (d *Docker) warmObjects(ctx context.Context) (map[string]*warmHalf, error) {
	of := []string{"--filter", "label=" + labelProduct + "=" + d.cfg.Prefix, "--filter", "label=" + labelWarm}
	byKey := map[string]*warmHalf{}
	at := func(key string) *warmHalf {
		if byKey[key] == nil {
			byKey[key] = &warmHalf{}
		}
		return byKey[key]
	}
	vols, err := d.lines(ctx, append([]string{"volume", "ls", "-q"}, of...)...)
	if err != nil {
		return nil, err
	}
	got, err := d.inspect(ctx, "volume", vols)
	if err != nil {
		return nil, err
	}
	for _, v := range got {
		h := at(v.Labels[labelWarm])
		h.volume, h.volumeAt = v.Name, createdAt(v.CreatedAt)
	}
	refs, err := d.lines(ctx, append([]string{"image", "ls", "--format", "{{.Repository}}:{{.Tag}}"}, of...)...)
	if err != nil {
		return nil, err
	}
	refs = slices.DeleteFunc(refs, func(ref string) bool { return strings.Contains(ref, "<none>") })
	for _, ref := range refs {
		if got, err = d.inspect(ctx, "image", []string{ref}); err != nil || len(got) != 1 {
			return nil, errors.Join(err, fmt.Errorf("docker: image inspect of %s gave %d answers", ref, len(got)))
		}
		h := at(got[0].Config.Labels[labelWarm])
		h.image, h.imageAt = ref, createdAt(got[0].Created)
	}
	return byKey, nil
}

// removeHalfStates removes the image or the volume of a key that lacks the other, when no container uses it, and
// names each such state gone.
func (d *Docker) removeHalfStates(ctx context.Context) ([]string, []WarmGone, error) {
	byKey, err := d.warmObjects(ctx)
	if err != nil {
		return nil, nil, err
	}
	var out []string
	var states []WarmGone
	var errs []error
	for _, key := range slices.Sorted(maps.Keys(byKey)) {
		h := byKey[key]
		gone, err := d.removeHalf(ctx, h)
		if err != nil {
			errs = append(errs, fmt.Errorf("remove the half of the warm state %s: %w", key, err))
		}
		if len(gone) > 0 {
			states = append(states, WarmGone{Key: key, Image: h.image, Volume: h.volume})
		}
		out = append(out, gone...)
	}
	return out, states, errors.Join(errs...)
}

func (d *Docker) removeHalf(ctx context.Context, h *warmHalf) ([]string, error) {
	if (h.image != "") == (h.volume != "") {
		return nil, nil
	}
	kind, name, images, volumes := "image", h.image, []string{h.image}, []string(nil)
	if h.volume != "" {
		kind, name, images, volumes = "volume", h.volume, nil, []string{h.volume}
	}
	busy, err := d.warmInUse(ctx, images, volumes)
	if err != nil || busy {
		return nil, err
	}
	if err := d.remove(ctx, kind, []string{name}); err != nil {
		return nil, err
	}
	return []string{kind + " " + name}, nil
}
