package main

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

var (
	eoniq      = domain.Repo{Host: "github.com", Path: "oursky/eoniq"}
	protobufC  = domain.Repo{Host: "github.com", Path: "protobuf-c/protobuf-c"}
	unity      = domain.Repo{Host: "github.com", Path: "throwtheswitch/unity"}
	calibrated = domain.Repo{Host: "github.com", Path: "oursky/horitrix-calibration"}
)

// eoniqModules are the submodules of a repository whose default branch names two repositories outside the
// organisation, in mixed case and with a .git suffix, and one of the organisation by its SSH url.
var eoniqModules = gitModules("https://github.com/protobuf-c/protobuf-c", "https://github.com/ThrowTheSwitch/Unity.git",
	"git@github.com:oursky/horitrix-calibration.git")

// eoniqRead is that repository's read set, with the App installed on it and its organisation's submodule.
func eoniqRead(f stubForge) *readSets {
	f.heads, f.modules = map[domain.Repo]domain.Commit{eoniq: "c1"}, map[domain.Commit]string{"c1": eoniqModules}
	return newReadSets(f, func(context.Context) ([]domain.Repo, error) { return []domain.Repo{eoniq, calibrated}, nil }, nil)
}

func eoniqStart(reads *readSets) error {
	return admitReads(reads)(context.Background(), domain.Task{ID: "t1", Repo: eoniq})
}

func TestSubmodulesOutsideTheInstallationStartAndAreLeftOutWithNoQuestionToGitHubAboutThem(t *testing.T) {
	t.Parallel()
	calls := 0
	reads := eoniqRead(stubForge{calls: &calls})
	if err := eoniqStart(reads); err != nil {
		t.Fatalf("submodules outside the installation refused the start: %v", err)
	}
	s, err := reads.For(context.Background(), domain.RepoSettings(eoniq), "")
	want := []domain.ReadMember{{Repo: eoniq, Reason: domain.ReadOwn}, {Repo: calibrated, Reason: domain.ReadSubmodule}}
	if err != nil || len(s.Members) != 2 || s.Members[0] != want[0] || s.Members[1] != want[1] {
		t.Fatalf("read set %+v, %v: want the own repository and the installed submodule alone", s.Members, err)
	}
	if len(s.LeftOut) != 2 || s.LeftOut[0] != protobufC || s.LeftOut[1] != unity {
		t.Fatalf("left out %+v: want the two submodules the installation does not cover, so the proxy marks their refused fetch", s.LeftOut)
	}
	if err := eoniqStart(reads); err != nil || calls != 2 {
		t.Fatalf("a second start got %v after %d forge calls, want it to pass on the head and the file kept, the two calls of the first", err, calls)
	}
}

func TestThePolicyOfTheReadSetLeavesOutTheSubmodulesOutsideTheInstallation(t *testing.T) {
	t.Parallel()
	s, err := eoniqRead(stubForge{}).For(context.Background(), domain.RepoSettings(eoniq), "")
	if err != nil {
		t.Fatal(err)
	}
	if p := (domain.Settings{}).PolicyFor(domain.BoxProxy, 1, domain.Rule{}, s, nil); !p.LeavesOut(unity) || !p.LeavesOut(protobufC) || p.LeavesOut(calibrated) {
		t.Fatalf("the Box policy leaves out %+v, want the two outside the installation alone", p.LeftOut)
	}
}

func TestAPersonsStartOnARepositoryWithASubmoduleOutsideTheInstallationMakesTheTaskAndMintsNoTokenForIt(t *testing.T) {
	t.Parallel()
	r := readRig(t)
	r.declare("example-org/shop-web", shopDefault, "../ui-kit.git", "https://github.com/ThrowTheSwitch/Unity.git")
	r.do(startJSON("Mia", "example-org/shop-web", "Read the code")).has(t, http.StatusCreated)
	if got := r.tokensFor("throwtheswitch/unity"); len(got) != 0 {
		t.Errorf("tokens were minted for the submodule outside the installation: %+v", got)
	}
}

func TestAGitModulesFileWithMoreUncoveredSubmodulesThanOnceWasAllowedStartsAndLeavesThemAllOut(t *testing.T) {
	t.Parallel()
	urls := make([]string, 11)
	for i := range urls {
		urls[i] = fmt.Sprintf("https://github.com/someone/lib%d", i)
	}
	calls := 0
	f := stubForge{calls: &calls}
	f.heads, f.modules = map[domain.Repo]domain.Commit{eoniq: "c1"}, map[domain.Commit]string{"c1": gitModules(urls...)}
	reads := newReadSets(f, func(context.Context) ([]domain.Repo, error) { return []domain.Repo{eoniq}, nil }, nil)
	if err := eoniqStart(reads); err != nil {
		t.Fatalf("eleven submodules outside the installation refused the start: %v", err)
	}
	s, err := reads.For(context.Background(), domain.RepoSettings(eoniq), "")
	if err != nil || len(s.LeftOut) != len(urls) || len(s.Members) != 1 || calls != 2 {
		t.Fatalf("left out %d of %d, members %+v, %d forge calls, %v: want all left out, the own repository alone, and the head and file the only calls", len(s.LeftOut), len(urls), s.Members, calls, err)
	}
}
