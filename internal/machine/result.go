package machine

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// ResultScan asks the runner of a running task for the files at path on its desk's share, with their sizes and sums.
func (c *Control) ResultScan(ctx context.Context, id domain.TaskID, path string) (wire.ResultScanned, error) {
	var out wire.ResultScanned
	h, t, err := c.filesHolder(ctx, id)
	if err != nil {
		return out, err
	}
	if err := call(ctx, h.link, wire.KindResultScan, wire.ResultScan{Fence: fenceOf(t), Path: path}, &out); err != nil {
		return out, fmt.Errorf("list %s on the desk of %s: %w", path, id, err)
	}
	return out, nil
}

// ResultUpload asks the runner of a running task to put each file below dir on its desk's share to its address.
func (c *Control) ResultUpload(ctx context.Context, id domain.TaskID, dir string, puts []wire.ResultPut) error {
	h, t, err := c.filesHolder(ctx, id)
	if err != nil {
		return err
	}
	if err := call(ctx, h.link, wire.KindResultUpload, wire.ResultUpload{Fence: fenceOf(t), Dir: dir, Puts: puts}, nil); err != nil {
		return fmt.Errorf("upload the files of %s: %w", id, err)
	}
	return nil
}

func (c *Control) filesHolder(ctx context.Context, id domain.TaskID) (*holding, domain.Task, error) {
	t, err := c.deskOf(ctx, id)
	if err != nil {
		return nil, t, err
	}
	h, ok := c.held(t.Runner)
	switch {
	case !ok:
		return nil, t, fmt.Errorf("publish of %s: the link moved off this replica: %w", id, domain.ErrLinkMoving)
	case h.proto < wire.ProtoResultFiles:
		return nil, t, fmt.Errorf("publish of %s: its runner speaks protocol %d, before %d, which reads the desk's files: %w: %w",
			id, h.proto, wire.ProtoResultFiles, domain.ErrOldRunner, domain.ErrRefused)
	}
	return h, t, nil
}
