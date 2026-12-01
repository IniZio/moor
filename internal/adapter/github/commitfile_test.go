package github_test

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

const homeName = "example-org/team-home"

var (
	homeRepo = domain.Repo{Host: "github.com", Path: homeName}
	ana      = githubtest.User{ID: 7, Login: "ana", Name: "Ana", Repositories: []string{homeName}}
	ben      = githubtest.User{ID: 8, Login: "ben", Name: "Ben", ReadOnly: []string{homeName}}
)

func identityRig(t *testing.T) (*githubtest.Fake, *github.Identity) {
	t.Helper()
	fake := githubtest.NewForTest(t)
	id, err := github.NewIdentity(github.IdentityConfig{
		ClientID: githubtest.ClientID, ClientSecret: githubtest.ClientSecret, WebURL: fake.URL(), APIBase: fake.URL(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return fake, id
}

// tokenOf signs u in through the device flow and gives their access token.
func tokenOf(t *testing.T, fake *githubtest.Fake, id *github.Identity, u githubtest.User) string {
	t.Helper()
	ctx := context.Background()
	fake.SignInAs(u)
	d, err := id.DeviceStart(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := id.DevicePoll(ctx, d); !errors.Is(err, domain.ErrDevicePending) {
		t.Fatalf("first poll: %v", err)
	}
	pair, err := id.DevicePoll(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	return pair.Access
}

func saveReview(text, base string) domain.FileCommit {
	return domain.FileCommit{Repo: homeRepo, Branch: "main", Path: "tasks/review.md", Text: text, Message: "Tighten the review task", BaseBlob: base}
}

func TestASaveCommitsTheFileToTheBranchAsThePersonWhoseTokenItIs(t *testing.T) {
	fake, id := identityRig(t)
	fake.SetBranchFile(homeName, "main", "tasks/review.md", "Review the pull request.")
	token := tokenOf(t, fake, id, ana)

	got, err := id.CommitFile(context.Background(), token, saveReview("Review the pull request closely.", githubtest.BlobOf("Review the pull request.")))
	if err != nil {
		t.Fatal(err)
	}
	if got.Blob != githubtest.BlobOf("Review the pull request closely.") || got.Commit == "" {
		t.Fatalf("committed %+v", got)
	}
	want := []githubtest.Written{{Repo: homeName, Branch: "main", Path: "tasks/review.md", Text: "Review the pull request closely.", Message: "Tighten the review task", By: "ana"}}
	if w := fake.Written(); !reflect.DeepEqual(w, want) {
		t.Fatalf("written %+v, want %+v", w, want)
	}
}

func TestANewFileIsSavedWithNoBaseBlob(t *testing.T) {
	fake, id := identityRig(t)
	token := tokenOf(t, fake, id, ana)
	if _, err := id.CommitFile(context.Background(), token, saveReview("Review it.", "")); err != nil {
		t.Fatal(err)
	}
	if text, ok := fake.BranchFile(homeName, "main", "tasks/review.md"); !ok || text != "Review it." {
		t.Fatalf("main has %q, %v", text, ok)
	}
}

func TestASaveOverAFileThatChangedSinceItWasReadIsAConflict(t *testing.T) {
	for name, base := range map[string]string{
		"older blob":   githubtest.BlobOf("Review the change."),
		"no base blob": "",
	} {
		t.Run(name, func(t *testing.T) {
			fake, id := identityRig(t)
			fake.SetBranchFile(homeName, "main", "tasks/review.md", "Review the pull request.")
			token := tokenOf(t, fake, id, ana)
			_, err := id.CommitFile(context.Background(), token, saveReview("Mine.", base))
			if !errors.Is(err, domain.ErrConflict) || errors.Is(err, domain.ErrPushRefused) {
				t.Fatalf("err %v, want a conflict", err)
			}
			if text, _ := fake.BranchFile(homeName, "main", "tasks/review.md"); text != "Review the pull request." || len(fake.Written()) != 0 {
				t.Fatalf("main has %q, written %+v", text, fake.Written())
			}
		})
	}
}

func TestASaveTheForgeRefusesIsAPushRefusalThatSaysWhy(t *testing.T) {
	cases := map[string]struct {
		who   githubtest.User
		setup func(*githubtest.Fake)
		why   string
	}{
		"read-only person": {who: ben, setup: func(*githubtest.Fake) {}, why: "403"},
		"protected branch": {who: ana, setup: func(f *githubtest.Fake) { f.Protect(homeName, "main") }, why: "pull request"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			fake, id := identityRig(t)
			fake.SetBranchFile(homeName, "main", "tasks/review.md", "Review the pull request.")
			c.setup(fake)
			token := tokenOf(t, fake, id, c.who)
			_, err := id.CommitFile(context.Background(), token, saveReview("Mine.", githubtest.BlobOf("Review the pull request.")))
			if !errors.Is(err, domain.ErrPushRefused) || errors.Is(err, domain.ErrConflict) || !strings.Contains(err.Error(), c.why) {
				t.Fatalf("err %v, want a push refusal naming %q", err, c.why)
			}
			if len(fake.Written()) != 0 {
				t.Fatalf("written %+v", fake.Written())
			}
		})
	}
}

func TestTheAppsOwnTokenCannotSaveAFile(t *testing.T) {
	fake, id := identityRig(t)
	fake.SetBranchFile(homeName, "main", "tasks/review.md", "Review the pull request.")
	_, err := id.CommitFile(context.Background(), githubtest.TokenFor("4242", []string{"team-home"}), saveReview("Mine.", githubtest.BlobOf("Review the pull request.")))
	if err == nil || len(fake.Written()) != 0 {
		t.Fatalf("err %v, written %+v", err, fake.Written())
	}
}

func TestAPullRequestOpensFromABranchThePersonStartedFromMain(t *testing.T) {
	fake, id := identityRig(t)
	ctx := context.Background()
	fake.SetBranchFile(homeName, "main", "tasks/review.md", "Review the pull request.")
	fake.Protect(homeName, "main")
	token := tokenOf(t, fake, id, ana)

	save := saveReview("Review the pull request closely.", githubtest.BlobOf("Review the pull request."))
	save.Branch, save.From = "moor/ana/review", "main"
	first, err := id.CommitFile(ctx, token, save)
	if err != nil {
		t.Fatal(err)
	}
	save.Text, save.BaseBlob = "Review the pull request very closely.", first.Blob
	if _, err := id.CommitFile(ctx, token, save); err != nil {
		t.Fatalf("a second save to the same branch: %v", err)
	}
	url, err := id.OpenPullRequest(ctx, token, domain.NewPullRequest{Repo: homeRepo, Head: "moor/ana/review", Base: "main", Title: "Tighten the review task", Body: "From the portal."})
	if err != nil {
		t.Fatal(err)
	}
	opened := fake.Opened()
	if len(opened) != 1 || !strings.HasSuffix(url, "/example-org/team-home/pull/"+strconv.Itoa(opened[0].Number)) {
		t.Fatalf("url %q, opened %+v", url, opened)
	}
	if pr := opened[0]; pr.Author != "ana" || pr.Branch != "moor/ana/review" || pr.Title != "Tighten the review task" {
		t.Fatalf("opened %+v", pr)
	}
	if text, _ := fake.BranchFile(homeName, "main", "tasks/review.md"); text != "Review the pull request." {
		t.Fatalf("main changed to %q", text)
	}
	if text, _ := fake.BranchFile(homeName, "moor/ana/review", "tasks/review.md"); text != "Review the pull request very closely." {
		t.Fatalf("the branch has %q", text)
	}
}

func TestAPullRequestTheForgeRefusesIsAPushRefusal(t *testing.T) {
	fake, id := identityRig(t)
	fake.SetBranchFile(homeName, "main", "tasks/review.md", "Review the pull request.")
	token := tokenOf(t, fake, id, ben)
	_, err := id.OpenPullRequest(context.Background(), token, domain.NewPullRequest{Repo: homeRepo, Head: "moor/ben/review", Base: "main", Title: "Tighten the review task"})
	if !errors.Is(err, domain.ErrPushRefused) || len(fake.Opened()) != 0 {
		t.Fatalf("err %v, opened %+v", err, fake.Opened())
	}
}
