package docker

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// RemovedImage is an image RemoveOldImages took off the host, with the bytes Docker gave for it. Layers it shares with
// an image that stays are not freed.
type RemovedImage struct {
	Image string
	Bytes int64
}

// RemoveOldImages removes the tags the portal named to this runner before and names no longer, and the other released
// tags of the repositories it named or the fallbacks are from, never by prune. A released tag carries the source label
// the release pipeline sets, so it can be pulled again and a local build of the same repository stays; reading it from
// the image, not from what this process was told, lets a runner that restarted for a new build remove the builds before.
// Images named now, in keep, the fallbacks, any sharing an id with those, and any a container uses stay. A failed
// removal is joined into the error and the others go on.
func (d *Docker) RemoveOldImages(ctx context.Context, named Images, keep []string) ([]RemovedImage, error) {
	d.tidy.Lock()
	defer d.tidy.Unlock()
	told := d.noteNamed(named)
	kept := refsOf(named.or(d.cfg.Images), d.cfg.Images)
	for _, im := range keep {
		kept[refOf(im)] = true
	}
	old, bytes, err := d.oldImages(ctx, told, repoSet(told, refsOf(d.cfg.Images)), kept)
	if err != nil {
		return nil, err
	}
	var removed []RemovedImage
	var errs []error
	for _, l := range old {
		if _, err := d.run(ctx, "rmi", l.ref()); err != nil {
			errs = append(errs, fmt.Errorf("remove %s: %w", l.ref(), err))
			continue
		}
		removed = append(removed, RemovedImage{Image: l.ref(), Bytes: bytes[l.id]})
	}
	return removed, errors.Join(errs...)
}

func (d *Docker) noteNamed(named Images) map[string]bool {
	d.noteOffered(named)
	d.mu.Lock()
	defer d.mu.Unlock()
	maps.Copy(d.told, refsOf(named))
	return maps.Clone(d.told)
}

// releasedSource is the label the release pipeline puts on the task images it builds.
const releasedSource = "org.opencontainers.image.source"

// oldImages are the images to remove, and the bytes of each by id: the free ones the portal named before, and the
// free released tags of repos.
func (d *Docker) oldImages(ctx context.Context, told, repos, keep map[string]bool) ([]listed, map[string]int64, error) {
	free, err := d.freeImages(ctx, keep, func(l listed) bool { return told[l.ref()] || repos[l.repo] && l.tag != "<none>" })
	if err != nil {
		return nil, nil, err
	}
	ids := make([]string, len(free))
	for i, l := range free {
		ids[i] = l.id
	}
	got, err := d.inspect(ctx, "image", slices.Compact(slices.Sorted(slices.Values(ids))))
	if err != nil {
		return nil, nil, err
	}
	released, bytes := map[string]bool{}, map[string]int64{}
	for _, im := range got {
		released[im.ID] = im.Config.Labels[releasedSource] != ""
		bytes[im.ID] = im.Size
	}
	var old []listed
	for _, l := range free {
		if told[l.ref()] || released[l.id] {
			old = append(old, l)
		}
	}
	return old, bytes, nil
}

// freeImages are the images that pick chooses and that keep, a container or a pull under way does not hold, nor share an
// id with an image keep names.
func (d *Docker) freeImages(ctx context.Context, keep map[string]bool, pick func(listed) bool) ([]listed, error) {
	all, err := d.listImages(ctx)
	if err != nil {
		return nil, err
	}
	usedIDs, usedRefs, err := d.usedImages(ctx)
	if err != nil {
		return nil, err
	}
	keepIDs := map[string]bool{}
	for _, l := range all {
		if keep[l.ref()] {
			keepIDs[l.id] = true
		}
	}
	var free []listed
	for _, l := range all {
		if pick(l) && !keep[l.ref()] && !keepIDs[l.id] && !usedIDs[l.id] && !usedRefs[l.ref()] && !d.pulling(l.ref()) {
			free = append(free, l)
		}
	}
	return free, nil
}

// repoSet is the repositories of the refs in the sets.
func repoSet(sets ...map[string]bool) map[string]bool {
	out := map[string]bool{}
	for _, s := range sets {
		for ref := range s {
			out[repoOf(ref)] = true
		}
	}
	return out
}

// listed is one row of the host's image list.
type listed struct{ repo, tag, id string }

func (l listed) ref() string { return l.repo + ":" + l.tag }

func (d *Docker) listImages(ctx context.Context) ([]listed, error) {
	out, err := d.run(ctx, "image", "ls", "--no-trunc", "--format", "{{.Repository}}\t{{.Tag}}\t{{.ID}}")
	if err != nil {
		return nil, err
	}
	var rows []listed
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Split(strings.TrimSpace(line), "\t"); len(f) == 3 && f[0] != "<none>" {
			rows = append(rows, listed{repo: f[0], tag: f[1], id: f[2]})
		}
	}
	return rows, nil
}

// usedImages are the ids and the names of the images the host's containers were made from, all of them, not only this
// runner's: an image any container uses stays.
func (d *Docker) usedImages(ctx context.Context) (ids, refs map[string]bool, err error) {
	cs, err := d.lines(ctx, "ps", "-a", "-q", "--no-trunc")
	if err != nil {
		return nil, nil, err
	}
	ids, refs = map[string]bool{}, map[string]bool{}
	if len(cs) == 0 {
		return ids, refs, nil
	}
	// A container removed after the listing uses no image; the others are still on stdout.
	out, err := d.run(ctx, append([]string{"container", "inspect", "--format", "{{.Image}} {{.Config.Image}}"}, cs...)...)
	if err != nil && !vanished(err) {
		return nil, nil, err
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) > 0 {
			ids[f[0]] = true
		}
		if len(f) > 1 {
			refs[refOf(f[1])] = true
		}
	}
	return ids, refs, nil
}

// pulling tells whether a pull of ref is under way, since a start waits on it.
func (d *Docker) pulling(ref string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for im := range d.flights {
		if refOf(im) == ref {
			return true
		}
	}
	return false
}

// repoOf is an image name without its tag or digest, as Docker lists it in the repository column.
func repoOf(image string) string {
	if i := strings.IndexByte(image, '@'); i >= 0 {
		image = image[:i]
	}
	if i := strings.LastIndexByte(image, ':'); i > strings.LastIndexByte(image, '/') {
		image = image[:i]
	}
	return image
}

// refOf is an image name as Docker lists it in a repository:tag pair, with the tag latest when the name gives none.
func refOf(image string) string {
	repo := repoOf(image)
	if tag, ok := strings.CutPrefix(image[len(repo):], ":"); ok {
		return repo + ":" + tag
	}
	return repo + ":latest"
}

func refsOf(sets ...Images) map[string]bool {
	out := map[string]bool{}
	for _, s := range sets {
		for _, im := range []string{s.Box, s.Desk, s.Relay, s.Proxy} {
			if im != "" {
				out[refOf(im)] = true
			}
		}
	}
	return out
}
