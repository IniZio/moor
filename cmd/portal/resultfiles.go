package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime"
	"path"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/web"
	"github.com/IniZio/moor/internal/wire"
)

// uploadLife is how long an address the runner puts a file to stays good. A PUT that starts in time may run longer.
const uploadLife = 15 * time.Minute

func (r results) Gather(ctx context.Context, id domain.TaskID, at, entry string) (domain.ResultManifest, error) {
	if !keepsFiles(r.blobs) {
		return domain.ResultManifest{}, fmt.Errorf("publish %s: %w", at, domain.ErrNoBlobStore)
	}
	scanned, err := r.desks.ResultScan(ctx, id, at)
	if err != nil {
		return domain.ResultManifest{}, fmt.Errorf("publish %s: %w", at, err)
	}
	m, err := manifestOf(at, entry, scanned)
	if err != nil {
		return m, err
	}
	puts, err := r.missing(ctx, id, m)
	if err != nil {
		return m, fmt.Errorf("publish %s: %w", at, err)
	}
	if err := r.desks.ResultUpload(ctx, id, scanned.Dir, puts); err != nil {
		return m, fmt.Errorf("publish %s: %w", at, err)
	}
	return m, nil
}

// keepsFiles says b is a blob store that keeps files, not domain.NoBlobs.
func keepsFiles(b domain.BlobStore) bool {
	_, none := b.(domain.NoBlobs)
	return b != nil && !none
}

func (r results) missing(ctx context.Context, id domain.TaskID, m domain.ResultManifest) ([]wire.ResultPut, error) {
	held := make([]bool, len(m.Files))
	var checks errgroup.Group
	checks.SetLimit(domain.BlobsAtOnce)
	for i, f := range m.Files {
		checks.Go(func() error {
			_, err := r.blobs.Head(ctx, domain.ResultBlobKey(id, f.Sum))
			held[i] = err == nil
			return nil
		})
	}
	_ = checks.Wait()
	var puts []wire.ResultPut
	sent := map[domain.BlobSum]bool{}
	for i, f := range m.Files {
		if held[i] || sent[f.Sum] {
			continue
		}
		sent[f.Sum] = true
		up, err := r.blobs.PresignPut(ctx, domain.ResultBlobKey(id, f.Sum), f.Size, f.Sum, uploadLife)
		if err != nil {
			return nil, fmt.Errorf("address the upload of %s: %w", f.Path, err)
		}
		puts = append(puts, wire.ResultPut{Path: f.Path, Size: f.Size, URL: up.URL, Header: up.Header})
	}
	return puts, nil
}

// manifestOf is the manifest of what a scan of at found, with entry its page: the one file at at, index.html, index.md,
// else the one .html file in the folder, else its one .md file.
func manifestOf(at, entry string, scanned wire.ResultScanned) (domain.ResultManifest, error) {
	if len(scanned.Files) == 0 {
		return domain.ResultManifest{}, fmt.Errorf("%w: %s holds no files to publish", domain.ErrRefused, at)
	}
	m := domain.ResultManifest{Entry: cmp.Or(entry, defaultEntry(at, scanned))}
	for _, f := range scanned.Files {
		var sum domain.BlobSum
		if err := sum.UnmarshalText([]byte(f.SHA256)); err != nil {
			return m, fmt.Errorf("publish %s: the runner gave %s no sha256: %w", at, f.Path, err)
		}
		m.Files = append(m.Files, domain.ResultFile{Path: f.Path, Size: f.Size, Sum: sum, ContentType: contentType(f.Path)})
	}
	if _, ok := m.File(m.Entry); !ok {
		return m, fmt.Errorf("%w: %s holds no %s: name the page to open as entry, a path inside the folder", domain.ErrRefused, at, m.Entry)
	}
	if err := m.Check(); err != nil {
		return m, fmt.Errorf("%w: %w", domain.ErrRefused, err)
	}
	return m, nil
}

// defaultEntry is the page a publish opens when it names none: the one file at at, index.html, index.md, or else the one
// .html file at the top of the folder, or failing that its one .md file. With none of them it is index.html, which the
// manifest then lacks.
func defaultEntry(at string, scanned wire.ResultScanned) string {
	if !strings.HasSuffix(at, "/") && len(scanned.Files) == 1 && path.Clean(at) == path.Join(scanned.Dir, scanned.Files[0].Path) {
		return scanned.Files[0].Path
	}
	var html, md []string
	has := map[string]bool{}
	for _, f := range scanned.Files {
		has[f.Path] = true
		if !strings.Contains(f.Path, "/") {
			html, md = appendIf(html, f.Path, ".html"), appendIf(md, f.Path, ".md")
		}
	}
	switch {
	case has["index.html"]:
		return "index.html"
	case has["index.md"]:
		return "index.md"
	case len(html) == 1:
		return html[0]
	case len(html) == 0 && len(md) == 1:
		return md[0]
	}
	return "index.html"
}

func appendIf(pages []string, p, ext string) []string {
	if path.Ext(p) == ext {
		return append(pages, p)
	}
	return pages
}

func contentType(p string) string {
	if ext := path.Ext(p); ext == ".md" || ext == ".markdown" {
		return "text/markdown; charset=utf-8"
	}
	if t := mime.TypeByExtension(path.Ext(p)); t != "" {
		return t
	}
	return "application/octet-stream"
}

func (r results) PublishFiles(ctx context.Context, id domain.TaskID, in web.FilesResult) (web.ResultReceipt, error) {
	reviewed, err := r.db.HasNote(ctx, id, domain.PhaseReview)
	if err != nil {
		return web.ResultReceipt{}, fmt.Errorf("look for the review note of %s: %w", id, err)
	}
	sum, err := filesDigest(in, reviewed)
	if err != nil {
		return web.ResultReceipt{}, err
	}
	_, err = r.answers.Publish(ctx, id, task.PublishInput{
		Output: in.Output, Line: in.Line, Summary: in.Summary, EntryURL: r.public + "/results/" + string(id) + "/" + task.EntryURLVersion,
		Digest: sum, Manifest: &in.Manifest, Report: in.Report, Withdraw: in.Withdraw,
	})
	if err != nil {
		return web.ResultReceipt{}, err //nolint:wrapcheck // the web branches on the task service's own errors
	}
	return r.receipt(ctx, id, sum)
}

// filesDigest names a publish by its files, line, summary and withdrawals, so the same call again is the same version.
// Once the review turn is sent the same files make a new version, the one the turn asks for.
func filesDigest(in web.FilesResult, reviewed bool) (string, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return "", fmt.Errorf("name the publish: %w", err)
	}
	sum := sha256.Sum256(append([]byte("files "+strconv.FormatBool(reviewed)+" "), b...))
	return hex.EncodeToString(sum[:]), nil
}
