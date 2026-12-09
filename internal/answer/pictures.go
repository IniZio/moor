package answer

import (
	"context"
	"fmt"
	"io"
	"log/slog"

	"github.com/IniZio/moor/internal/domain"
)

// pictures stores the pictures the version's summary shows from its own files where the answer shows them, and gives
// each one's address by its path. It runs before the delivery's lock, since it reads blobs and calls the forge. A
// picture it cannot store shows as a link; when the store fails, the task notes why and every picture is a link.
func (s *Service) pictures(ctx context.Context, t domain.Task, w Writer, target domain.DeliveryTarget, v domain.ResultVersion) map[string]string {
	store, ok := w.(PictureStore)
	if !ok || s.d.Blobs == nil || v.Manifest == nil {
		return nil
	}
	files := s.readPictures(ctx, t.ID, domain.PicturesToShow(v.Summary, *v.Manifest))
	if len(files) == 0 {
		return nil
	}
	shown, err := store.StorePictures(ctx, target, t.Spec.Name, files)
	if err != nil {
		slog.Warn("show the summary's pictures as links", "task", t.ID, "error", err)
		if _, noteErr := s.d.Tasks.PicturesFailed(ctx, t.ID, err.Error()); noteErr != nil {
			slog.Warn("note why the pictures are links", "task", t.ID, "error", noteErr)
		}
		return nil
	}
	return shown
}

// readPictures reads each file from the blob store, and leaves out one it cannot read.
func (s *Service) readPictures(ctx context.Context, id domain.TaskID, files []domain.ResultFile) []domain.PictureFile {
	var out []domain.PictureFile
	for _, f := range files {
		body, err := s.readBlob(ctx, id, f)
		if err != nil {
			slog.Warn("show a picture as a link", "task", id, "path", f.Path, "error", err)
			continue
		}
		out = append(out, domain.PictureFile{Path: f.Path, Body: body})
	}
	return out
}

func (s *Service) readBlob(ctx context.Context, id domain.TaskID, f domain.ResultFile) ([]byte, error) {
	rc, err := s.d.Blobs.Get(ctx, domain.ResultBlobKey(id, f.Sum), domain.BlobRange{})
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", f.Path, err)
	}
	defer func() { _ = rc.Close() }()
	body, err := io.ReadAll(io.LimitReader(rc, domain.MaxShownPictureBytes+1))
	if err == nil && int64(len(body)) != f.Size {
		err = fmt.Errorf("the blob store holds %d bytes, not %d", len(body), f.Size)
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", f.Path, err)
	}
	return body, nil
}
