package main

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/IniZio/moor/internal/adapter/blobs"
	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// publisher is what a publish goes through.
type publisher interface {
	Publish(ctx context.Context, id domain.TaskID, in task.PublishInput) (task.Outcome, error)
}

// stage is what publishOne works through: the task service, the store it reads, and the publisher.
type stage struct {
	svc   *task.Service
	reads task.Store
	pub   publisher
}

// publishOne stands in for a runner and an agent on a task a webhook started: it takes a waiting task up to running,
// then publishes a result with the line and the address, one version more than the task has.
func (s stage) publishOne(ctx context.Context, id domain.TaskID, line, url string) error {
	svc, reads, pub := s.svc, s.reads, s.pub
	t, err := reads.Load(ctx, id)
	if err != nil {
		return fmt.Errorf("load task %s: %w", id, err)
	}
	if t.State == domain.Queued {
		if err := toRunning(ctx, svc, reads, id); err != nil {
			return err
		}
	}
	versions, err := reads.Versions(ctx, id)
	if err != nil {
		return fmt.Errorf("versions of %s: %w", id, err)
	}
	digest := "dev-" + string(id) + "-v" + strconv.Itoa(len(versions)+1)
	if _, err := pub.Publish(ctx, id, task.PublishInput{Line: line, EntryURL: url, Digest: digest}); err != nil {
		return fmt.Errorf("publish: %w", err)
	}
	return nil
}

// publishTask publishes a result on a task of the database. It holds no GitHub App, so the answer a pull request's
// task owes stays owing: the portal posts answers.
func publishTask(ctx context.Context, dsn, idText, line, url string) error {
	db, err := store.Open(ctx, dsn)
	if err != nil {
		return fmt.Errorf("open the database: %w", err)
	}
	defer db.Close()
	svc := task.New(db, clock{}, task.Config{Answerable: map[domain.EventSource]bool{github.Source: true}})
	return stage{svc, db, svc}.publishOne(ctx, domain.TaskID(idText), line, url)
}

// blobStore is the blob store PORTAL_BLOBS_* names, as the portal reads it, or domain.NoBlobs when none is set.
func blobStore() (domain.BlobStore, error) {
	c := blobs.Config{
		Endpoint: os.Getenv("PORTAL_BLOBS_ENDPOINT"), Bucket: os.Getenv("PORTAL_BLOBS_BUCKET"), Region: os.Getenv("PORTAL_BLOBS_REGION"),
		AccessKey: os.Getenv("PORTAL_BLOBS_ACCESS_KEY"), SecretKey: os.Getenv("PORTAL_BLOBS_SECRET_KEY"), Prefix: os.Getenv("PORTAL_BLOBS_PREFIX"),
	}
	if !c.Set() {
		return domain.NoBlobs{}, nil
	}
	s, err := blobs.New(c)
	if err != nil {
		return nil, fmt.Errorf("PORTAL_BLOBS_*: %w", err)
	}
	return s, nil
}

// keepsFiles says b is a blob store that keeps files, not domain.NoBlobs.
func keepsFiles(b domain.BlobStore) bool {
	_, none := b.(domain.NoBlobs)
	return b != nil && !none
}

// publishFolder stands in for a runner and an agent publishing the folder dir on a task a webhook started: it takes a
// waiting task up to running, puts the files in the blob store and publishes them against the outputs the task's spec
// declares, as the publish tool does.
func publishFolder(ctx context.Context, dsn, idText, line, dir string) error {
	b, err := blobStore()
	if err != nil {
		return err
	}
	if !keepsFiles(b) {
		return fmt.Errorf("publish %s: %w: set PORTAL_BLOBS_*", dir, domain.ErrNoBlobStore)
	}
	files, err := readFolder(dir)
	if err != nil {
		return err
	}
	db, err := store.Open(ctx, dsn)
	if err != nil {
		return fmt.Errorf("open the database: %w", err)
	}
	defer db.Close()
	id := domain.TaskID(idText)
	svc := task.New(db, clock{}, task.Config{Answerable: map[domain.EventSource]bool{github.Source: true}, Blobs: b})
	if err := toRunning(ctx, svc, db, id); err != nil {
		return err
	}
	t, err := db.Load(ctx, id)
	if err != nil {
		return fmt.Errorf("load task %s: %w", id, err)
	}
	v, err := db.TaskSpecAt(ctx, t.Spec.File, t.SpecVersion)
	if err != nil {
		return fmt.Errorf("the spec of task %s: %w", id, err)
	}
	spec, err := yamlfile.ParseTaskSpec([]byte(v.Text))
	if err != nil {
		return fmt.Errorf("the spec of task %s: %w", id, err)
	}
	if err := (filePublisher{svc, b}).publish(ctx, id, spec, line, files); err != nil {
		return err
	}
	return turnEnded(ctx, svc, db, id)
}

// turnEnded reports that the agent of task id stopped after its publish, as the runner does, so a delivery it owes goes
// out.
func turnEnded(ctx context.Context, svc *task.Service, db *store.Store, id domain.TaskID) error {
	_, found, err := db.NewestNote(ctx, id, domain.PhaseTurn)
	if err != nil {
		return fmt.Errorf("the turns of %s: %w", id, err)
	}
	turn := int64(1)
	if found {
		turn = 2
	}
	t, err := db.Load(ctx, id)
	if err != nil {
		return fmt.Errorf("load task %s: %w", id, err)
	}
	_, err = svc.Report(ctx, id, task.Report{Kind: task.TurnEnded, Run: t.Run, Turn: turn})
	return wrap("turn ended", err)
}

// readFolder is every file below dir by its path inside it.
func readFolder(dir string) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return fmt.Errorf("name %s: %w", p, err)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return fmt.Errorf("read %s: %w", p, err)
		}
		files[filepath.ToSlash(rel)] = data
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	return files, nil
}

// toRunning takes a waiting task up to running, as a runner taking its slot and bringing its parts up does.
func toRunning(ctx context.Context, svc *task.Service, reads task.Store, id domain.TaskID) error {
	t, err := reads.Load(ctx, id)
	if err != nil {
		return fmt.Errorf("load task %s: %w", id, err)
	}
	if t.State != domain.Queued {
		return nil
	}
	if _, err := svc.Report(ctx, id, task.Report{Kind: task.SlotTaken, Runner: "build-1"}); err != nil {
		return fmt.Errorf("slot taken: %w", err)
	}
	if _, err := svc.Report(ctx, id, task.Report{Kind: task.PartsUp, Run: 1}); err != nil {
		return fmt.Errorf("parts up: %w", err)
	}
	return nil
}
