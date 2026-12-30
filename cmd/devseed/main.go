// Command devseed fills a development database with synthetic tasks in every state, through the store, so a
// screen can be looked at before a runner is connected. It adds to what is there and never reads credentials.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func main() {
	dsn := flag.String("database-url", os.Getenv("PORTAL_DATABASE_URL"), "Postgres URL (PORTAL_DATABASE_URL)")
	playName := flag.String("play", "", "start one task and play it over time instead of seeding: run, hold, fail or review")
	pace := flag.Duration("pace", 2*time.Second, "how long one wait of a played script lasts")
	resultURL := flag.String("result-url", "https://results.example/page", "address a played task publishes as its result page")
	repo := flag.String("repo", "example-org/shop-web", "repository of a played task, which Settings must allow for its page to be useful")
	publish := flag.String("publish", "", "publish a result on the task with this number, as a runner and an agent would")
	line := flag.String("line", "Five of five flows passed.", "the one line of the result published with -publish")
	folder := flag.String("folder", "", "with -publish, publish this folder's files as the publish tool does, to the blob store PORTAL_BLOBS_* names")
	total := flag.Int("tasks", envCount("DEVSEED_TASKS"), "seed this many tasks in all, the scenes and older ones after them, to scroll the Tasks list (DEVSEED_TASKS); 0 seeds the scenes alone")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var err error
	switch {
	case *publish != "" && *folder != "":
		err = publishFolder(ctx, *dsn, *publish, *line, *folder)
	case *publish != "":
		err = publishTask(ctx, *dsn, *publish, *line, *resultURL)
	case *playName != "":
		err = playOne(ctx, *dsn, *playName, *repo, *pace, *resultURL)
	default:
		err = seed(ctx, *dsn, time.Now().UTC(), *total)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "devseed:", err)
		os.Exit(1)
	}
}

// playOne starts a task and plays a script on it, printing the task's number first so a caller can open its page.
func playOne(ctx context.Context, dsn, name, repoText string, pace time.Duration, resultURL string) error {
	repo, err := domain.ParseRepo(repoText)
	if err != nil {
		return fmt.Errorf("repository: %w", err)
	}
	db, err := store.Open(ctx, dsn)
	if err != nil {
		return fmt.Errorf("open the database: %w", err)
	}
	defer db.Close()
	id, err := db.NextTaskID(ctx)
	if err != nil {
		return fmt.Errorf("task number: %w", err)
	}
	p := &player{
		svc:   task.New(db, clock{}, task.Config{Answerable: map[domain.EventSource]bool{"github": true}}),
		store: db, id: id, repo: repo, pace: pace, resultURL: resultURL, runner: "build-1",
	}
	if err := p.start(ctx, name, "Mia", "Add a wishlist button to the product page and keep it after sign-in"); err != nil {
		return err
	}
	fmt.Println(id)
	return p.play(ctx, name)
}

func envCount(name string) int {
	n, _ := strconv.Atoi(os.Getenv(name))
	return max(n, 0)
}

// seed fills the database with the blob store PORTAL_BLOBS_* names. With none, the runs that publish files are left
// out, and it says so.
func seed(ctx context.Context, dsn string, now time.Time, total int) error {
	blobs, err := blobStore()
	if err != nil {
		return err
	}
	if !keepsFiles(blobs) {
		fmt.Fprintln(os.Stderr, "devseed: no blob store (PORTAL_BLOBS_*), so the Regression check runs, which publish files, are left out")
	}
	return run(ctx, dsn, blobs, now, total)
}

func run(ctx context.Context, dsn string, blobs domain.BlobStore, now time.Time, total int) error {
	db, err := store.Open(ctx, dsn)
	if err != nil {
		return fmt.Errorf("open the database: %w", err)
	}
	defer db.Close()
	if err := seedSavedTask(ctx, db, now); err != nil {
		return err
	}
	if err := seedRegression(ctx, db, now); err != nil {
		return err
	}
	if err := seedTry(ctx, db, now); err != nil {
		return err
	}
	checks := regressionScenes
	if !keepsFiles(blobs) {
		checks = nil
	}
	list := slices.Concat(scenes, inboxScenes, checks, markdownScenes, []scene{conversation, twoQuestions, talking, slacked, appliedPrepare}, heldScenes)
	if err := seedScenes(ctx, db, blobs, now, append(list, olderScenes(total-len(list))...)); err != nil {
		return err
	}
	if err := seedQueue(ctx, db, now); err != nil {
		return err
	}
	if err := seedHosts(ctx, db, now); err != nil {
		return err
	}
	if err := seedSettingsProposal(ctx, db, now); err != nil {
		return err
	}
	return wrap("watch", db.SetWatch(ctx, "Mia", domain.SpecScope("Dependency check"), true))
}
