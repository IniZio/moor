package docker

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// haveWarm checks the warm state a Box would start from is on this machine. It is never pulled: it was built here.
func (d *Docker) haveWarm(ctx context.Context, w *domain.WarmState) error {
	if w == nil {
		return nil
	}
	if _, err := d.run(ctx, "image", "inspect", "--format", "{{.Id}}", w.Image); err != nil {
		return fmt.Errorf("docker: the warm state %s is not on this machine: %w", w.Key, err)
	}
	if w.Volume == "" {
		return nil
	}
	if _, err := d.run(ctx, "volume", "inspect", "--format", "{{.Name}}", w.Volume); err != nil {
		return fmt.Errorf("docker: the warm state %s has no golden volume on this machine: %w", w.Key, err)
	}
	return nil
}

// goldenScript copies the golden volume into the Box's own inner Docker volume. The marker, written last, makes a
// repeat for a Box of the same generation keep what that Box's Docker wrote, and a copy cut short is made again.
const goldenScript = `[ -e /to/.moor-golden ] || { cp -a /from/. /to/ && touch /to/.moor-golden; }`

// copyGolden fills the Box's inner Docker volume from the warm state's golden volume, which only this step mounts,
// and read-only.
func (d *Docker) copyGolden(ctx context.Context, l layout) error {
	w, k := l.spec.Warm, l.spec.Key
	if w == nil || w.Volume == "" {
		return nil
	}
	name := d.name(k.Task, "golden")
	if _, err := d.run(ctx, "rm", "-f", name); err != nil {
		return err
	}
	args := append([]string{"run", "--rm", "--name", name}, d.labels(k, "golden")...)
	args = append(args, "--network", "none", "--user", "root", "--entrypoint", "sh",
		"-v", w.Volume+":/from:ro", "-v", d.name(k.Task, volBoxDocker)+":/to", l.spec.Images.Box, "-c", goldenScript)
	if _, err := d.run(ctx, args...); err != nil {
		return fmt.Errorf("docker: copy the golden volume of the warm state %s: %w", w.Key, err)
	}
	return nil
}
