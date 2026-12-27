package runner

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// ResumeLine is typed in place of the prompt to the agent of a reopened task whose saved session was put back, before
// the line that reopened it.
const ResumeLine = "[desk] This task was reopened after it ended, and your session was put back as it was. Files that were never pushed are gone; the conversation so far is also in " + HandoverFile + ". The message that reopened the task follows."

// unresumed is why a saved session was not put back, in words for the task's rows.
type unresumed string

func (e unresumed) Error() string { return string(e) }

const (
	notFetched  unresumed = "its saved files could not be fetched"
	notSame     unresumed = "a saved file is not the one that was saved"
	notDeclared unresumed = "its saved files are not the session this desk image declares"
	notPut      unresumed = "its saved files could not be put back in the desk"
	newerOne    unresumed = "it started a new session before the saved one was put back"
)

// restore puts back the saved session the start carries before the agent starts. One that cannot be put back is dropped
// from s, so the agent starts on the summary as a start without one does, and one note says why.
func (r *Runner) restore(ctx context.Context, j *job, s *wire.TaskStart) {
	if s.Session == nil {
		return
	}
	err := r.putBack(ctx, *s)
	if err == nil {
		return
	}
	r.cfg.Log.Warn("the saved session was not put back", "task", s.Task, "run", s.Run, "err", err)
	why := notPut
	_ = errors.As(err, &why)
	r.send(j, s.Fence, domain.NoteText(domain.PhaseSessionNotResumed, domain.UnresumedWords(s.Harness, string(why))))
	s.Session = nil
}

// putBack fetches every file and checks its size and sha256 before it writes any, below the folder the launcher
// declares, then the id in the declared id file, last: the launcher resumes the id it finds there. A start sent again
// finds its id there and writes nothing, as the agent may have added to the files since.
func (r *Runner) putBack(ctx context.Context, s wire.TaskStart) error {
	d, err := r.declaration(ctx, s.Task, s.Harness)
	if err != nil {
		return err
	}
	id, err := sessionIDOf(d, s.Session.Files)
	if err != nil {
		return err
	}
	if done, err := r.resumable(ctx, s.Task, d, id); err != nil || done {
		return err
	}
	began := time.Now()
	bodies, err := fetchAll(ctx, cmp.Or(r.cfg.RestoreWait, sessionWait), s.Session.Files)
	if err != nil {
		return err
	}
	fetched := time.Since(began)
	if err := r.putFiles(ctx, s, d, id, bodies); err != nil {
		return err
	}
	r.cfg.Log.Info("the saved session was put back", "task", s.Task, "run", s.Run, "files", len(bodies), "fetched", fetched, "placed", time.Since(began)-fetched)
	return nil
}

// putFiles writes each fetched file below the declared folder, then the id in the declared id file.
func (r *Runner) putFiles(ctx context.Context, s wire.TaskStart, d sessionDecl, id string, bodies [][]byte) error {
	for i, f := range s.Session.Files {
		if err := r.cfg.Host.PutDesk(ctx, s.Task, d.folder, f.Path, bodies[i]); err != nil {
			return fmt.Errorf("%w: %w", notPut, err)
		}
	}
	if id == "" {
		return nil
	}
	if err := r.cfg.Host.PutDesk(ctx, s.Task, path.Dir(d.idFile), path.Base(d.idFile), []byte(id+"\n")); err != nil {
		return fmt.Errorf("%w: %w", notPut, err)
	}
	return nil
}

// declaration is the session the desk image's launcher of harness declares.
func (r *Runner) declaration(ctx context.Context, task, harness string) (sessionDecl, error) {
	none := unresumed("this desk image keeps no session for " + harness)
	if !harnessName.MatchString(harness) {
		return sessionDecl{}, none
	}
	text, found, err := r.readDesk(ctx, task, launchers, harness+".session")
	d, ok := declOf(text)
	switch {
	case err != nil:
		return sessionDecl{}, err
	case !found || !ok:
		return sessionDecl{}, none
	}
	return d, nil
}

// resumable tells whether the id file holds id already, as a start sent again after the files went back finds it, and
// refuses one that holds another, which the agent started before the saved one came back.
func (r *Runner) resumable(ctx context.Context, task string, d sessionDecl, id string) (bool, error) {
	if id == "" {
		return false, nil
	}
	held, _, err := r.readDesk(ctx, task, path.Dir(d.idFile), path.Base(d.idFile))
	switch held = strings.TrimSpace(held); {
	case err != nil:
		return false, err
	case held == id:
		return true, nil
	case held != "":
		return false, newerOne
	}
	return false, nil
}

// sessionIDOf is the id the declaration named the files by, read from their paths, which must each be a file below the
// folder the declaration names, all of one id; empty for a declaration whose files name no id.
func sessionIDOf(d sessionDecl, files []wire.SessionGet) (string, error) {
	var size int64
	for _, f := range files {
		size += f.Size
	}
	if len(files) == 0 || len(files) > domain.MaxSessionFiles || size > domain.MaxSessionBytes {
		return "", notDeclared
	}
	named := globRE(d.files)
	id, err := idOfPath(named, files[0].Path)
	for _, f := range files[1:] {
		if other, ferr := idOfPath(named, f.Path); err == nil && (ferr != nil || other != id) {
			err = notDeclared
		}
	}
	return id, err
}

// idOfPath is the id in a file's path as named matches it, empty when the glob names none.
func idOfPath(named *regexp.Regexp, p string) (string, error) {
	m := named.FindStringSubmatch(p)
	switch {
	case !fs.ValidPath(p) || m == nil:
		return "", notDeclared
	case len(m) == 1:
		return "", nil
	case !sessionID.MatchString(m[1]):
		return "", notDeclared
	}
	return m[1], nil
}

// globRE matches the paths a declared glob names, with the {id} in it as its one group.
func globRE(glob string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString("^")
	for _, part := range strings.SplitAfter(glob, "{id}") {
		lit, hasID := strings.CutSuffix(part, "{id}")
		for _, c := range lit {
			switch c {
			case '*':
				b.WriteString("[^/]*")
			case '?':
				b.WriteString("[^/]")
			default:
				b.WriteString(regexp.QuoteMeta(string(c)))
			}
		}
		if hasID {
			b.WriteString("([^/]+)")
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}

// fetchAll reads each file from its address within wait for all of them, refusing one whose size or sha256 is not the one
// saved.
func fetchAll(ctx context.Context, wait time.Duration, files []wire.SessionGet) ([][]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	bodies := make([][]byte, len(files))
	for i, f := range files {
		body, err := fetch(ctx, f)
		if err != nil {
			return nil, err
		}
		if sum := sha256.Sum256(body); int64(len(body)) != f.Size || domain.BlobSum(sum).String() != f.SHA256 {
			return nil, notSame
		}
		bodies[i] = body
	}
	return bodies, nil
}

func fetch(ctx context.Context, f wire.SessionGet) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", notFetched, unsigned(err))
	}
	for k, v := range f.Header {
		req.Header.Set(k, v)
	}
	res, err := putClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", notFetched, unsigned(err))
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: %s gave %s", notFetched, f.Path, res.Status)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, f.Size+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", notFetched, unsigned(err))
	}
	return body, nil
}
