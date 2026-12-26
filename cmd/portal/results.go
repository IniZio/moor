package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/answer"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/web"
	"github.com/IniZio/moor/internal/wire"
)

// taskScope is the kind of the token a task's desk presents to publish. It is minted the way a proxy's token is, under the
// same key, so any replica checks it with no table. A proxy refuses it, since it is no proxy's kind, and this
// route refuses a proxy's token, so neither opens the other's routes.
const taskScope domain.ProxyKind = "task"

// scoped is access with the task scope's token added, which the runner hands to the desk.
func (t tokens) scoped(portal string) func(domain.Task) wire.ProxyAccess {
	base := t.access(portal)
	return func(task domain.Task) wire.ProxyAccess {
		a := base(task)
		a.TaskToken = t.mint(task.ID, taskScope)
		return a
	}
}

func (t tokens) VerifyTask(id domain.TaskID, token string) bool {
	kind, sig, _ := strings.Cut(token, ".")
	got, err := base64.RawURLEncoding.DecodeString(sig)
	return err == nil && domain.ProxyKind(kind) == taskScope && hmac.Equal(got, t.sum(id, taskScope))
}

// results takes the pages a desk publishes. The page is kept in the database with its version and served by the
// portal itself, and a task that answers an event posts its answer in the same call.
type results struct {
	tokens  tokens
	answers *answer.Service
	db      *store.Store
	public  string
	blobs   domain.BlobStore
	desks   deskFiles
}

// deskFiles reads a running task's desk for the publish tool, through its runner.
type deskFiles interface {
	ResultScan(ctx context.Context, id domain.TaskID, path string) (wire.ResultScanned, error)
	ResultUpload(ctx context.Context, id domain.TaskID, dir string, puts []wire.ResultPut) error
}

func newResults(cfg config, db *store.Store, answers *answer.Service, desks deskFiles) results {
	return results{tokens: newTokens(cfg.secretKey), answers: answers, db: db, public: strings.TrimRight(cfg.publicURL, "/"), blobs: cfg.blobStore, desks: desks}
}

func (r results) Publish(ctx context.Context, id domain.TaskID, token string, in web.ResultInput) (web.ResultReceipt, error) {
	if !r.tokens.VerifyTask(id, token) {
		return web.ResultReceipt{}, domain.ErrBadToken
	}
	page := []byte(in.Page)
	out, err := r.answers.Publish(ctx, id, task.PublishInput{
		Output: in.Name, Line: strings.TrimSpace(in.Line), Summary: in.Summary, EntryURL: r.public + "/results/" + string(id) + "/" + task.EntryURLVersion,
		Digest: digest(in), Page: page, Report: in.Report, Withdraw: in.Withdraw,
	})
	if err != nil {
		return web.ResultReceipt{}, err //nolint:wrapcheck // the web branches on the task service's own errors
	}
	return r.receipt(ctx, out.Task.ID, digest(in))
}

func (r results) ResultWords(ctx context.Context, id domain.TaskID) (domain.ResultWords, error) {
	return r.answers.ResultWords(ctx, id) //nolint:wrapcheck // the answer service names the task
}

func (r results) Outputs(ctx context.Context, id domain.TaskID) (domain.Declared, error) {
	d, err := r.answers.Outputs(ctx, id)
	if err != nil {
		return d, fmt.Errorf("the outputs of task %s: %w", id, err)
	}
	return d, nil
}

func (r results) PublishRules(ctx context.Context, id domain.TaskID) (string, error) {
	return r.answers.PublishRules(ctx, id) //nolint:wrapcheck // the answer service names the task
}

// digest names a publish by its output, page, line, summary and the key of the run of the tool that made it, so a call
// the tool repeats is the same version, a deliberate second publish of the same page is a new one, and two outputs
// that hold the same page are two versions.
func digest(in web.ResultInput) string {
	sum := sha256.New()
	for _, part := range []string{in.Name, in.Key, in.Line, in.Summary, in.Page} {
		sum.Write([]byte(strconv.Itoa(len(part)) + ":" + part))
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// receipt reads the task again, since the answer posted in the same call has moved it on from what the publish left.
func (r results) receipt(ctx context.Context, id domain.TaskID, digest string) (web.ResultReceipt, error) {
	t, err := r.db.Load(ctx, id)
	if err != nil {
		return web.ResultReceipt{}, fmt.Errorf("read task %s: %w", id, err)
	}
	versions, err := r.db.Versions(ctx, id)
	if err != nil {
		return web.ResultReceipt{}, fmt.Errorf("read the versions of %s: %w", id, err)
	}
	for _, v := range versions {
		if v.Digest == digest {
			return receiptOf(t, versions, v), nil
		}
	}
	return web.ResultReceipt{}, fmt.Errorf("task %s: %w: the version just published is gone", t.ID, domain.ErrNotFound)
}

// receiptOf names the output once the task has several, or its main one has a name.
func receiptOf(t domain.Task, versions []domain.ResultVersion, v domain.ResultVersion) web.ResultReceipt {
	got := web.ResultReceipt{Version: v.N, URL: v.EntryURL, State: t.State.String()}
	if v.Output != domain.ResultOutput || len(domain.MainVersions(versions)) < len(versions) {
		got.Output, got.Rev = v.Output, domain.OutputRev(versions, v.N)
	}
	return got
}

func (r results) Page(ctx context.Context, id domain.TaskID, version int) (domain.ResultPage, error) {
	return r.db.Page(ctx, id, version) //nolint:wrapcheck // the web branches on domain.ErrNotFound
}

// signLife is how long a signature lasts at least. Signatures made within one hour are the same, so a browser caches files.
const signLife = time.Hour

func (r results) Sign(id domain.TaskID, version int, path string) string {
	exp, sig := r.tokens.signFile(id, version, path, time.Now().Truncate(signLife).Add(2*signLife))
	return url.Values{"exp": {exp}, "sig": {sig}}.Encode()
}

func (r results) Signed(id domain.TaskID, version int, path, exp, sig string) bool {
	return r.tokens.signedFile(id, version, path, exp, sig, time.Now())
}

func (r results) Read(ctx context.Context, id domain.TaskID, f domain.ResultFile, part domain.BlobRange) (io.ReadCloser, error) {
	body, err := r.blobs.Get(ctx, domain.ResultBlobKey(id, f.Sum), part)
	if err != nil {
		return nil, fmt.Errorf("read %s of %s: %w", f.Path, id, err)
	}
	return body, nil
}
