package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/machine"
)

var (
	eoniq      = domain.Repo{Host: "github.com", Path: "oursky/eoniq"}
	protobufC  = domain.Repo{Host: "github.com", Path: "protobuf-c/protobuf-c"}
	unity      = domain.Repo{Host: "github.com", Path: "throwtheswitch/unity"}
	calibrated = domain.Repo{Host: "github.com", Path: "oursky/horitrix-calibration"}
)

// eoniqModules are the submodules of a repository whose default branch names two public repositories outside the
// organisation, in mixed case and with a .git suffix, and one private repository of the organisation by its SSH url.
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

func TestPublicSubmodulesOutsideTheInstallationStartAndGetNoToken(t *testing.T) {
	t.Parallel()
	asked := 0
	reads := eoniqRead(stubForge{public: map[domain.Repo]bool{protobufC: true, unity: true}, asked: &asked})
	if err := eoniqStart(reads); err != nil {
		t.Fatalf("public submodules refused the start: %v", err)
	}
	s, err := reads.For(context.Background(), domain.RepoSettings(eoniq), "")
	want := []domain.ReadMember{{Repo: eoniq, Reason: domain.ReadOwn}, {Repo: calibrated, Reason: domain.ReadSubmodule}}
	if err != nil || len(s.Members) != 2 || s.Members[0] != want[0] || s.Members[1] != want[1] {
		t.Fatalf("read set %+v, %v: want the own repository and the installed submodule alone", s.Members, err)
	}
	if err := eoniqStart(reads); err != nil || asked != 2 {
		t.Fatalf("a second start got %v after %d asks, want it to pass on the two answers kept", err, asked)
	}
}

func TestAPrivateSubmoduleOutsideTheInstallationIsStillRefusedBesidePublicOnes(t *testing.T) {
	t.Parallel()
	err := eoniqStart(eoniqRead(stubForge{public: map[domain.Repo]bool{protobufC: true}}))
	var refused *machine.RefusedStart
	want := domain.SubmodulesNotInstalled(eoniq, []domain.Repo{unity})
	if !errors.As(err, &refused) || refused.Reason != want {
		t.Fatalf("the start got %v, want it refused with %q", err, want)
	}
}

func TestAGitHubThatCannotSayASubmoduleIsPublicRefusesTheStartWithoutBlamingTheApp(t *testing.T) {
	t.Parallel()
	err := eoniqStart(eoniqRead(stubForge{publicFail: errors.New("403 API rate limit exceeded")}))
	var refused *machine.RefusedStart
	if !errors.As(err, &refused) || strings.Contains(refused.Reason, "not installed") || !strings.Contains(refused.Reason, "rate limit") {
		t.Fatalf("the start got %v, want it refused with GitHub's error and no word of the App", err)
	}
}

func TestAPersonsStartOnARepositoryWithAPublicSubmoduleOutsideTheInstallationMakesTheTask(t *testing.T) {
	t.Parallel()
	r := readRig(t)
	r.declare("example-org/shop-web", shopDefault, "../ui-kit.git", "https://github.com/ThrowTheSwitch/Unity.git")
	r.do(startJSON("Mia", "example-org/shop-web", "Read the code")).has(t, http.StatusCreated)
	if got := r.tokensFor("throwtheswitch/unity"); len(got) != 0 {
		t.Errorf("tokens were minted for the public submodule: %+v", got)
	}
}

func TestTheReadSetLeavesOutThePublicSubmodulesOutsideTheInstallation(t *testing.T) {
	t.Parallel()
	reads := eoniqRead(stubForge{public: map[domain.Repo]bool{protobufC: true, unity: true}})
	s, err := reads.For(context.Background(), domain.RepoSettings(eoniq), "")
	if err != nil || len(s.LeftOut) != 2 || s.LeftOut[0] != protobufC || s.LeftOut[1] != unity {
		t.Fatalf("left out %+v, %v: want the two public submodules, so the proxy marks their refused fetch", s.LeftOut, err)
	}
	if p := (domain.Settings{}).PolicyFor(domain.BoxProxy, 1, domain.Rule{}, s, nil); !p.LeavesOut(unity) || p.LeavesOut(calibrated) {
		t.Fatalf("the Box policy leaves out %+v, want the public submodules alone", p.LeftOut)
	}
}

func TestAGitModulesFileWithMoreUncoveredSubmodulesThanTheCapAsksGitHubNothing(t *testing.T) {
	t.Parallel()
	urls := make([]string, maxPublicChecks+1)
	for i := range urls {
		urls[i] = fmt.Sprintf("https://github.com/someone/lib%d", i)
	}
	asked := 0
	f := stubForge{public: map[domain.Repo]bool{}, asked: &asked}
	f.heads, f.modules = map[domain.Repo]domain.Commit{eoniq: "c1"}, map[domain.Commit]string{"c1": gitModules(urls...)}
	reads := newReadSets(f, func(context.Context) ([]domain.Repo, error) { return []domain.Repo{eoniq}, nil }, nil)
	err := eoniqStart(reads)
	var refused *machine.RefusedStart
	if !errors.As(err, &refused) || refused.Reason != fmt.Sprintf("oursky/eoniq names %d submodules outside the GitHub App, and moor's limit is %d", maxPublicChecks+1, maxPublicChecks) || asked != 0 {
		t.Fatalf("the start got %v after %d asks, want it refused with the count and no ask", err, asked)
	}
}
