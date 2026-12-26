package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

const (
	launchers   = "/usr/local/lib/harness"
	sessionWait = time.Minute
)

var (
	harnessName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	// sessionID is an id with no path in it, as the id file, which Boxes can write, may hold anything.
	sessionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
)

// sessionDecl is what <launcher>.session declares: the folder, the glob of the files, and the file holding the {id}.
type sessionDecl struct{ folder, files, idFile string }

func declOf(text string) (sessionDecl, bool) {
	var d sessionDecl
	for line := range strings.Lines(text) {
		k, v, _ := strings.Cut(strings.TrimSpace(line), ": ")
		switch k {
		case "folder":
			d.folder = v
		case "files":
			d.files = v
		case "id-file":
			d.idFile = v
		}
	}
	return d, d.folder != "" && d.files != "" && (d.idFile != "" || !strings.Contains(d.files, "{id}"))
}

// sessionScan lists the declared files of the launch's agent session, none when nothing is declared or written yet.
func (r *Runner) sessionScan(st Stream) error {
	var s wire.SessionScan
	if err := decode(st, &s); err != nil {
		return err
	}
	if err := r.deskHeld(s.Fence); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.ctx, sessionWait)
	defer cancel()
	folder, glob, err := r.declared(ctx, s.Task, s.Harness)
	if err != nil {
		return err
	}
	if glob == "" {
		return reply(st, wire.SessionScanned{Files: []wire.SharedFile{}})
	}
	files, err := r.cfg.Host.DeskFiles(ctx, s.Task, folder, glob)
	if err != nil {
		return fmt.Errorf("runner: list the session of %s: %w", s.Task, err)
	}
	return reply(st, wire.SessionScanned{Files: files})
}

// sessionUpload puts the files of the launch's agent session to their addresses, read below the folder its launcher declares.
func (r *Runner) sessionUpload(st Stream) error {
	var s wire.SessionUpload
	if err := decode(st, &s); err != nil {
		return err
	}
	if err := r.deskHeld(s.Fence); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.ctx, sessionWait)
	folder, glob, err := r.declared(ctx, s.Task, s.Harness)
	cancel()
	if err != nil {
		return err
	}
	if glob == "" {
		return &wire.Error{Code: wire.CodeRefused, Msg: s.Harness + " declares no session"}
	}
	open := func(ctx context.Context, file string) (io.ReadCloser, error) {
		return r.cfg.Host.OpenDesk(ctx, s.Task, folder, file)
	}
	if err := r.putAll(s.Task, folder, s.Puts, open); err != nil {
		return err
	}
	return reply(st, struct{}{})
}

// declared is the session's folder and glob with the id put in, an empty glob when there is nothing to save.
func (r *Runner) declared(ctx context.Context, task, harness string) (string, string, error) {
	if !harnessName.MatchString(harness) {
		return "", "", &wire.Error{Code: wire.CodeBadRequest, Msg: fmt.Sprintf("%q is no launcher's name", harness)}
	}
	text, found, err := r.readDesk(ctx, task, launchers, harness+".session")
	d, ok := declOf(text)
	if err != nil || !found || !ok || !strings.Contains(d.files, "{id}") {
		return d.folder, d.files, err
	}
	id, found, err := r.readDesk(ctx, task, path.Dir(d.idFile), path.Base(d.idFile))
	id = strings.TrimSpace(id)
	switch {
	case err != nil || !found || id == "":
		return "", "", err
	case !sessionID.MatchString(id):
		return "", "", &wire.Error{Code: wire.CodeRefused, Msg: fmt.Sprintf("%s holds %q, which is no session id", d.idFile, id)}
	}
	return d.folder, strings.ReplaceAll(d.files, "{id}", id), nil
}

// readDesk reads the start of the file at name below dir on the desk, false when there is none.
func (r *Runner) readDesk(ctx context.Context, task, dir, name string) (string, bool, error) {
	body, err := r.cfg.Host.OpenDesk(ctx, task, dir, name)
	if errors.Is(err, domain.ErrRefused) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("runner: read %s/%s on the desk of %s: %w", dir, name, task, err)
	}
	b, err := io.ReadAll(io.LimitReader(body, 64<<10))
	if cerr := body.Close(); err == nil && cerr != nil && !errors.Is(cerr, domain.ErrRefused) {
		err = cerr
	}
	if err != nil {
		return "", false, fmt.Errorf("runner: read %s/%s on the desk of %s: %w", dir, name, task, err)
	}
	return string(b), true, nil
}
