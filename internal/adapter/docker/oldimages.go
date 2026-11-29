package docker

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
)

// RemovedImage is an image RemoveOldImages took off the host, with the size Docker listed it at.
type RemovedImage struct {
	Image, Size string
}

// RemoveOldImages removes the images of other releases that the portal's names left behind. An image is old when
// its repository is the repository of an image the portal names now or named before and its tag is another, and
// no container, running or stopped, uses it. It never goes by a name pattern and never prunes: whatever is not an
// exact repository match stays, dangling images included. The images named now, the runner's own fallback images and
// any image that shares an id with one of them stay. An image in use is skipped without a word and met again on the
// next call. A removal that fails is joined into the error and the others go on.
func (d *Docker) RemoveOldImages(ctx context.Context, named Images) ([]RemovedImage, error) {
	d.tidy.Lock()
	defer d.tidy.Unlock()
	repos := d.noteRepos(named)
	if len(repos) == 0 {
		return nil, nil
	}
	old, err := d.oldImages(ctx, repos, refsOf(named.or(d.cfg.Images), d.cfg.Images))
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
		removed = append(removed, RemovedImage{Image: l.ref(), Size: l.size})
	}
	return removed, errors.Join(errs...)
}

// noteRepos adds the repositories of the images named to those this runner has been told of, and gives them all.
func (d *Docker) noteRepos(named Images) map[string]bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, im := range []string{named.Box, named.Desk, named.Relay, named.Proxy} {
		if im != "" {
			d.repos[repoOf(im)] = true
		}
	}
	return maps.Clone(d.repos)
}

// oldImages are the listed images of the repositories whose tag is not in keep and whose id no kept image or container has.
func (d *Docker) oldImages(ctx context.Context, repos, keep map[string]bool) ([]listed, error) {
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
	var old []listed
	for _, l := range all {
		if repos[l.repo] && l.tag != "<none>" && !keep[l.ref()] && !keepIDs[l.id] && !usedIDs[l.id] && !usedRefs[l.ref()] && !d.pulling(l.ref()) {
			old = append(old, l)
		}
	}
	return old, nil
}

// listed is one row of the host's image list.
type listed struct{ repo, tag, id, size string }

func (l listed) ref() string { return l.repo + ":" + l.tag }

func (d *Docker) listImages(ctx context.Context) ([]listed, error) {
	out, err := d.run(ctx, "image", "ls", "--no-trunc", "--format", "{{.Repository}}\t{{.Tag}}\t{{.ID}}\t{{.Size}}")
	if err != nil {
		return nil, err
	}
	var rows []listed
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Split(strings.TrimSpace(line), "\t"); len(f) == 4 && f[0] != "<none>" {
			rows = append(rows, listed{repo: f[0], tag: f[1], id: f[2], size: f[3]})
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
	out, err := d.run(ctx, append([]string{"container", "inspect", "--format", "{{.Image}} {{.Config.Image}}"}, cs...)...)
	if err != nil {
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
