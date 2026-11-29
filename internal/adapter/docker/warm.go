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
	return nil
}
