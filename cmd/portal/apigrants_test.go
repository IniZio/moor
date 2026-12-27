package main

import (
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestThePolicyNamesEachRepositoryGrantedAnActionSettingsListsWithTheWordsGranted(t *testing.T) {
	t.Parallel()
	r := readRig(t)
	r.seed(granting("41", domain.ForgeRead, domain.ForgePullRequest))
	box := r.do(asProxy(http.MethodGet, "/internal/policy/41", newTokens(r.key).mint("41", domain.BoxProxy), ""))
	box.has(t, http.StatusOK, `{"host":"github.com","path":"example-org/ui-kit","actions":["read","pull_request"]}`)
	desk := r.do(asProxy(http.MethodGet, "/internal/policy/41", newTokens(r.key).mint("41", domain.DeskProxy), ""))
	desk.has(t, http.StatusOK)
	desk.lacks(t, "api_grants")
}

func TestThePolicyNamesNoAPIGrantForARepositoryGrantedNothingOrOneSettingsDoesNotList(t *testing.T) {
	t.Parallel()
	r := readRig(t)
	task := granting("41")
	task.Repos = append(task.Repos, domain.TaskRepo{Repo: domain.Repo{Host: "github.com", Path: "example-org/unlisted"}, Actions: []domain.ForgeAction{domain.ForgeRead}})
	r.seed(task)
	got := r.do(asProxy(http.MethodGet, "/internal/policy/41", newTokens(r.key).mint("41", domain.BoxProxy), ""))
	got.has(t, http.StatusOK)
	got.lacks(t, `"path":"example-org/ui-kit","actions"`, `"path":"example-org/unlisted","actions"`)
}
