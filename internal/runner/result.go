package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// scanWait bounds listing and hashing the files of a publish on the desk.
const scanWait = 10 * time.Minute

// uploadWait bounds the upload of a file of size bytes: a minute, and a second for each MiB.
func uploadWait(size int64) time.Duration { return time.Minute + time.Duration(size>>20)*time.Second }

// resultScan lists the files a publish names on the launch's desk share, with their sizes and sums.
func (r *Runner) resultScan(st Stream) error {
	var s wire.ResultScan
	if err := decode(st, &s); err != nil {
		return err
	}
	if err := r.deskHeld(s.Fence); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.ctx, scanWait)
	defer cancel()
	got, err := r.cfg.Host.ShareFiles(ctx, s.Task, s.Path)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return &wire.Error{Code: wire.CodeRefused, Msg: fmt.Sprintf("reading the files at %s took longer than %v, so the publish stopped", s.Path, scanWait)}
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
	wait := uploadWait(p.Size)
	ctx, cancel := context.WithTimeout(r.ctx, wait)
	defer cancel()
	err := r.upload(ctx, task, file, p)
	if errors.Is(err, context.DeadlineExceeded) {
		return &wire.Error{Code: wire.CodeRefused, Msg: fmt.Sprintf("uploading %s took longer than %v, so the publish stopped", file, wait)}
	}
	return err
}

func (r *Runner) upload(ctx context.Context, task, file string, p wire.ResultPut) error {
	body, err := r.cfg.Host.OpenShare(ctx, task, file)
	if errors.Is(err, domain.ErrRefused) {
		return &wire.Error{Code: wire.CodeRefused, Msg: refusedText(err)}
	}
	if err != nil {
		return fmt.Errorf("runner: read %s on the desk of %s: %w", file, task, err)
	}
	defer func() { _ = body.Close() }()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, p.URL, body)
	if err != nil {
		return fmt.Errorf("runner: the upload of %s has no address: %w", file, unsigned(err))
	}
	req.ContentLength = p.Size
	for k, v := range p.Header {
		req.Header.Set(k, v)
	}
	res, err := putClient.Do(req)
	if err != nil {
		return fmt.Errorf("runner: upload %s to %s: %w", file, req.URL.Host, unsigned(err))
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode/100 != 2 {
		said, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return &wire.Error{Code: wire.CodeRefused, Msg: fmt.Sprintf("the blob store refused %s, which may have changed since it was listed: %s %s", file, res.Status, strings.TrimSpace(string(said)))}
	}
	return nil
}

// putClient sends uploads to the blob store. It gives up on a connection or TLS handshake after 30 s and on an answer
// a minute after the body is sent; each upload's own deadline bounds the whole PUT.
var putClient = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	TLSHandshakeTimeout:   30 * time.Second,
	ResponseHeaderTimeout: time.Minute,
	IdleConnTimeout:       90 * time.Second,
	ForceAttemptHTTP2:     true,
}}

// unsigned is err without the address a *url.Error names: a signed upload address grants the PUT until it expires.
func unsigned(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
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
