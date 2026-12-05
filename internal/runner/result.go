package runner

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// resultScan lists the files a publish names on the launch's desk share, with their sizes and sums.
func (r *Runner) resultScan(st Stream) error {
	var s wire.ResultScan
	if err := decode(st, &s); err != nil {
		return err
	}
	if err := r.deskHeld(s.Fence); err != nil {
		return err
	}
	got, err := r.cfg.Host.ShareFiles(r.ctx, s.Task, s.Path)
	switch {
	case errors.Is(err, domain.ErrRefused):
		return &wire.Error{Code: wire.CodeRefused, Msg: refusedText(err)}
	case err != nil:
		return fmt.Errorf("runner: list %s on the desk of %s: %w", s.Path, s.Task, err)
	case len(got.Files) > domain.MaxResultFiles:
		return &wire.Error{Code: wire.CodeRefused, Msg: fmt.Sprintf("%s holds %d files, over the cap of %d", s.Path, len(got.Files), domain.MaxResultFiles)}
	}
	return reply(st, got)
}

// resultUpload puts each file to its address, one after another, streaming it from the desk.
func (r *Runner) resultUpload(st Stream) error {
	var s wire.ResultUpload
	if err := decode(st, &s); err != nil {
		return err
	}
	if err := r.deskHeld(s.Fence); err != nil {
		return err
	}
	for _, p := range s.Puts {
		if !fs.ValidPath(p.Path) {
			return &wire.Error{Code: wire.CodeBadRequest, Msg: fmt.Sprintf("%q is no path below the folder", p.Path)}
		}
		if err := r.put(s.Task, s.Dir+"/"+p.Path, p); err != nil {
			return err
		}
	}
	return reply(st, struct{}{})
}

func (r *Runner) put(task, file string, p wire.ResultPut) error {
	body, err := r.cfg.Host.OpenShare(r.ctx, task, file)
	if errors.Is(err, domain.ErrRefused) {
		return &wire.Error{Code: wire.CodeRefused, Msg: refusedText(err)}
	}
	if err != nil {
		return fmt.Errorf("runner: read %s on the desk of %s: %w", file, task, err)
	}
	defer func() { _ = body.Close() }()
	req, err := http.NewRequestWithContext(r.ctx, http.MethodPut, p.URL, body)
	if err != nil {
		return fmt.Errorf("runner: the upload of %s: %w", file, err)
	}
	req.ContentLength = p.Size
	for k, v := range p.Header {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("runner: upload %s: %w", file, err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode/100 != 2 {
		said, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return &wire.Error{Code: wire.CodeRefused, Msg: fmt.Sprintf("the blob store refused %s, which may have changed since it was listed: %s %s", file, res.Status, strings.TrimSpace(string(said)))}
	}
	return nil
}

func (r *Runner) deskHeld(f wire.Fence) error {
	h, found, err := r.held(r.ctx, f.Task)
	if err != nil {
		return err
	}
	if !found || h.Fence != f {
		return &wire.Error{Code: wire.CodeRefused, Msg: "the host does not run this launch of the task"}
	}
	return nil
}

func refusedText(err error) string {
	return strings.TrimPrefix(err.Error(), domain.ErrRefused.Error()+": ")
}
