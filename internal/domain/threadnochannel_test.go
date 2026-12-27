package domain_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAThreadWhoseChannelNamesNoRepositoryIsToldSoAndWhichRepositoriesMoorKnowsAndHowAPersonLinksOne(t *testing.T) {
	t.Parallel()
	got := domain.NoChannelText([]domain.Repo{threadWeb, threadAPI})
	want := "This thread has no repository of its own. This channel is linked to no repository, so you have no GitHub access.\n" +
		"moor knows these repositories:\n" +
		"- github.com/oursky/shop-web\n" +
		"- github.com/oursky/shop-api\n" +
		"If the work needs one, ask the person in this thread which.\n" +
		"A person links a channel to a repository by adding the channel to that repository's settings in moor. A repository's settings page is at /repositories/github.com/OWNER/NAME/spec on the moor portal."
	if got != want {
		t.Errorf("told\n%s\nwant\n%s", got, want)
	}
}

func TestAThreadWhoseChannelNamesNoRepositoryIsToldFortyNamesAndHowManyMore(t *testing.T) {
	t.Parallel()
	many := make([]domain.Repo, 43)
	for i := range many {
		many[i] = domain.Repo{Host: "github.com", Path: domain.RepoPath(fmt.Sprintf("oursky/r%d", i))}
	}
	got := domain.NoChannelText(many)
	if !strings.Contains(got, "- github.com/oursky/r39\n- and 3 more\n") || strings.Contains(got, "r40") {
		t.Errorf("told %q, want forty repositories and then and 3 more", got)
	}
}

func TestAThreadWhoseChannelNamesNoRepositoryAndMoorKnowsNoneStillSaysHowToLinkOne(t *testing.T) {
	t.Parallel()
	got := domain.NoChannelText(nil)
	if strings.Contains(got, "moor knows these") || !strings.Contains(got, "/repositories/github.com/OWNER/NAME/spec") || !strings.Contains(got, "you have no GitHub access") {
		t.Errorf("told %q, want no list, the no-access sentence and the settings page form", got)
	}
}

// A retry is a thread's task again, whatever its channel named: the kind, the access (none here), the prompt that told it
// the channel is linked to no repository.
func TestARetriedThreadOfAChannelNoRepositoryNamesKeepsItsKindItsNoAccessAndItsPrompt(t *testing.T) {
	t.Parallel()
	told := "fix it\n\n" + domain.NoChannelText([]domain.Repo{threadWeb})
	was := domain.Task{ID: "1", Repo: threadHome, Prompt: told, StartedBy: "kai", State: domain.Done, OwnsNoRepo: true, InThread: true, Repos: []domain.TaskRepo{{Repo: threadHome}}}
	got := was.Again("2", "kai")
	if !got.OwnsNoRepo || !got.InThread || got.Prompt != told || len(got.Repos) != 1 || len(got.Repos[0].Actions) != 0 || got.Repos[0].Repo != threadHome {
		t.Errorf("retry %+v, want a thread's task on the home with no access and the prompt of the first", got)
	}
}
