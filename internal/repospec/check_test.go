package repospec_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/repospec"
)

func (*memStore) Load(context.Context, domain.TaskID) (domain.Task, error) {
	return domain.Task{}, domain.ErrNotFound
}

func (*memStore) BlockedRequest(context.Context, domain.BlockedID) (domain.BlockedRequest, error) {
	return domain.BlockedRequest{}, domain.ErrNotFound
}

func (*memStore) SettleBlocked(context.Context, domain.BlockedScope, domain.Decision, string, time.Time) (int, error) {
	return 0, domain.ErrNotFound
}

func (stubParser) AllowHost(string, domain.HostPort, string) (string, error) {
	return "", errors.ErrUnsupported
}

type yamlParser struct{}

func (yamlParser) Parse(text string) (domain.RepoSpec, error) {
	spec, err := yamlfile.ParseRepoSpec([]byte(text))
	if err != nil {
		return spec, fmt.Errorf("parse: %w", err)
	}
	return spec, nil
}

func (yamlParser) Read(text string) (domain.RepoSpec, string, error) {
	spec, out, err := yamlfile.ReadRepoSpec([]byte(text))
	if err != nil {
		return spec, "", fmt.Errorf("read: %w", err)
	}
	return spec, string(out), nil
}

func (yamlParser) AllowHost(text string, host domain.HostPort, entry string) (string, error) {
	out, err := yamlfile.AllowRepoHost([]byte(text), host, entry)
	return string(out), err
}

type org struct{ settings domain.Settings }

func (o org) Newest(context.Context) (domain.Settings, error) { return o.settings, nil }

func hostPort(t *testing.T, text string) domain.HostPort {
	t.Helper()
	hp, err := domain.ParseHostPort(text)
	if err != nil {
		t.Fatal(err)
	}
	return hp
}

func checked(t *testing.T) *repospec.Service {
	t.Helper()
	settings := domain.Settings{Rules: []domain.Rule{
		{Name: "staging", Hosts: []domain.HostPort{hostPort(t, "api.example.com")}},
	}}
	return repospec.New(&memStore{saved: map[string][]domain.SettingsVersion{}}, yamlParser{}, clock{}, org{settings}, nil, "portal.example.com")
}

func TestCheckNamesTheOrgServiceThatARepoSecretsHostBelongsTo(t *testing.T) {
	text := "secrets:\n  stage:\n    hosts: [api.example.com]\n    send: {header: Authorization, form: \"Bearer {secret}\"}\n    allow: [\"GET /**\"]\n"
	got, err := checked(t).Check(context.Background(), text)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Line != 3 || !strings.Contains(got[0].Message, "staging") {
		t.Fatalf("problems %+v, want one on line 3 naming the org service staging", got)
	}
}

func TestCheckRefusesModelForgeAndPortalHosts(t *testing.T) {
	for _, host := range []string{"api.anthropic.com", "github.com", "api.github.com", "portal.example.com"} {
		got, err := checked(t).Check(context.Background(), "hosts:\n  - "+host+"\n")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Line != 2 || !strings.Contains(got[0].Message, host) {
			t.Errorf("%s: problems %+v, want one on line 2 naming it", host, got)
		}
	}
}

func TestCheckPassesAHostNoOrgRuleOwns(t *testing.T) {
	got, err := checked(t).Check(context.Background(), "hosts: [download.redis.io, api.example.com]\n")
	if err != nil || len(got) != 0 {
		t.Fatalf("problems %+v (%v), want none", got, err)
	}
}

func TestSaveRefusesASpecThatNamesTheForge(t *testing.T) {
	_, err := checked(t).Save(context.Background(), domain.RepoSpecSave{Repo: repo, SettingsSave: domain.SettingsSave{Text: "hosts: [github.com]\n", By: "mia"}})
	var invalid *domain.InvalidSettingsError
	if !errors.As(err, &invalid) {
		t.Fatalf("save of a spec naming github.com: %v, want an invalid document", err)
	}
}

func TestCheckRefusesAHostWhoseOrgRuleAddsACredentialAndPassesACredentialFreeOne(t *testing.T) {
	settings := domain.Settings{Rules: []domain.Rule{
		{Name: "google-storage-buckets", Hosts: []domain.HostPort{hostPort(t, "storage.googleapis.com")}},
		{Name: "npm", Hosts: []domain.HostPort{hostPort(t, "registry.npmjs.org")}, Credential: "npm"},
	}}
	svc := repospec.New(&memStore{saved: map[string][]domain.SettingsVersion{}}, yamlParser{}, clock{}, org{settings}, nil, "")
	text := "hosts:\n  - storage.googleapis.com: [\"GET /flutter_infra_release/**\"]\n  - registry.npmjs.org: [\"GET /left-pad\"]\n"
	got, err := svc.Check(context.Background(), text)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Line != 3 || !strings.Contains(got[0].Message, "npm") {
		t.Fatalf("problems %+v, want one on line 3 naming the org service npm", got)
	}
}
