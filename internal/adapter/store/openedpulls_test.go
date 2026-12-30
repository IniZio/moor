package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

const audit domain.SpecName = "dependency-audit"

var shop = domain.Repo{Host: "github.com", Path: "acme/shop"}

func pullOutput(t *testing.T, seq int64, kind domain.OutputKind, url string) domain.EventRow {
	t.Helper()
	data, err := json.Marshal(domain.OutputData{Kind: kind, URL: url})
	if err != nil {
		t.Fatal(err)
	}
	return domain.EventRow{Seq: seq, At: time.Unix(1000+seq, 0), Kind: domain.KindOutput, Data: data}
}

// ranTask stores a task of the repository that wrote rows, shaped by edit.
func ranTask(t *testing.T, s *Store, id string, repo domain.Repo, edit func(*domain.Task), rows ...domain.EventRow) {
	t.Helper()
	task := newTask(id, domain.Revision("rev-"+id))
	task.Repo, task.Spec.Name, task.Spec.File = repo, audit, "tasks/dependency-audit.yaml"
	if edit != nil {
		edit(&task)
	}
	task.LastSeq = int64(len(rows))
	for i := range rows {
		rows[i].Task = task.ID
	}
	if _, err := s.Save(context.Background(), domain.TaskWrite{Task: task, Create: true, Events: rows}); err != nil {
		t.Fatalf("save %s: %v", id, err)
	}
}

func pullURL(repo domain.Repo, n int) string { return fmt.Sprintf("https://%s/pull/%d", repo, n) }

func TestAPullRequestAnyMoorTaskOpenedIsListedForItsRepository(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	other := domain.Repo{Host: "github.com", Path: "acme/blog"}
	ranTask(t, s, "mine", shop, nil, pullOutput(t, 1, domain.OutputPullRequest, pullURL(shop, 3)))
	ranTask(t, s, "by-hand", shop, func(task *domain.Task) { task.Event = nil }, pullOutput(t, 1, domain.OutputPullRequest, pullURL(shop, 4)))
	ranTask(t, s, "another-spec", shop, func(task *domain.Task) { task.Spec.Name, task.Spec.File = "review", "tasks/review.yaml" },
		pullOutput(t, 1, domain.OutputPullRequest, pullURL(shop, 5)))
	ranTask(t, s, "another-repo", other, nil, pullOutput(t, 1, domain.OutputPullRequest, pullURL(other, 6)))
	ranTask(t, s, "free-prompt", shop, func(task *domain.Task) { task.Spec, task.Event = nil, nil }, pullOutput(t, 1, domain.OutputPullRequest, pullURL(shop, 7)))
	ranTask(t, s, "draft", shop, func(task *domain.Task) { task.DraftOf = audit }, pullOutput(t, 1, domain.OutputPullRequest, pullURL(shop, 8)))
	ranTask(t, s, "baseline", shop, func(task *domain.Task) { task.Event.Group, task.ArmRun = task.Event.Group.ForTry("t1"), "t1" },
		pullOutput(t, 1, domain.OutputPullRequest, pullURL(shop, 9)))
	ranTask(t, s, "armed", shop, func(task *domain.Task) { task.ArmRun = "armed" }, pullOutput(t, 1, domain.OutputPullRequest, pullURL(shop, 13)))
	ranTask(t, s, "branch-only", shop, nil, pullOutput(t, 1, domain.OutputBranchPush, "https://github.com/acme/shop/tree/bump"),
		pullOutput(t, 2, domain.OutputComment, pullURL(shop, 10)+"#issuecomment-1"))
	ranTask(t, s, "shadow-page", shop, nil, pullOutput(t, 1, domain.OutputPullRequest, "https://portal.example.com/tasks/9/pulls/1"),
		pullOutput(t, 2, domain.OutputPullRequest, "https://github.com/acme/shop-web/pull/11"),
		pullOutput(t, 3, domain.OutputPullRequest, "https://github.com/acme/shop/pull/x"))

	got, err := s.OpenedPulls(ctx, shop)
	want := []string{pullURL(shop, 7), pullURL(shop, 5), pullURL(shop, 4), pullURL(shop, 3)}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("pulls = %v, %v, want %v", got, err, want)
	}
}

func TestAPullRequestIsMatchedToItsRepositoryWithoutRegardToCase(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	ranTask(t, s, "t1", shop, nil, pullOutput(t, 1, domain.OutputPullRequest, "https://GitHub.com/Acme/Shop/pull/3"))
	got, err := s.OpenedPulls(context.Background(), domain.Repo{Host: "github.com", Path: "acme/shop"})
	if err != nil || len(got) != 1 {
		t.Fatalf("pulls = %v, %v", got, err)
	}
}

func TestARepositoryWithAnUnderscoreDoesNotMatchAnotherName(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	snake := domain.Repo{Host: "github.com", Path: "acme/web_app"}
	ranTask(t, s, "t1", snake, nil, pullOutput(t, 1, domain.OutputPullRequest, "https://github.com/acme/webXapp/pull/3"),
		pullOutput(t, 2, domain.OutputPullRequest, pullURL(snake, 4)))
	got, err := s.OpenedPulls(context.Background(), snake)
	if want := []string{pullURL(snake, 4)}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("pulls = %v, %v, want %v", got, err, want)
	}
}

func TestPullRequestsComeNewestFirstAtMostAHundredAndOnceEach(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	var rows []domain.EventRow
	for n := 1; n <= 105; n++ {
		rows = append(rows, pullOutput(t, int64(n), domain.OutputPullRequest, pullURL(shop, n)))
	}
	// A draft marked ready is reported again at the same address, which is still one pull request.
	rows = append(rows, pullOutput(t, 106, domain.OutputPullRequest, pullURL(shop, 105)))
	ranTask(t, s, "t1", shop, nil, rows...)
	got, err := s.OpenedPulls(context.Background(), shop)
	if err != nil || len(got) != 100 || got[0] != pullURL(shop, 105) || got[1] != pullURL(shop, 104) || got[99] != pullURL(shop, 6) {
		t.Fatalf("pulls = %d %v, %v", len(got), got[:min(3, len(got))], err)
	}
}

func TestAnEarlierTasksPullRequestComesAfterALaterTasks(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	ranTask(t, s, "old", shop, nil, pullOutput(t, 1, domain.OutputPullRequest, pullURL(shop, 1)))
	ranTask(t, s, "new", shop, nil, pullOutput(t, 1, domain.OutputBranchPush, "https://github.com/acme/shop/tree/bump"),
		pullOutput(t, 2, domain.OutputPullRequest, pullURL(shop, 2)))
	got, err := s.OpenedPulls(context.Background(), shop)
	if want := []string{pullURL(shop, 2), pullURL(shop, 1)}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("pulls = %v, %v, want %v", got, err, want)
	}
}
