package domain_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestDotResolvesToTheRepositoryTheRunStartedOn(t *testing.T) {
	started := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	handbook := domain.Repo{Host: "github.com", Path: "oursky/handbook"}
	grants := []domain.ForgeGrant{
		{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}},
		{Repo: handbook, Actions: []domain.ForgeAction{domain.ForgeRead}},
	}
	got, err := domain.ResolveGrants(grants, started)
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.TaskRepo{
		{Repo: started, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}},
		{Repo: handbook, Actions: []domain.ForgeAction{domain.ForgeRead}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("resolved %+v\nwant     %+v", got, want)
	}
	task := domain.Task{ID: "1", Repo: started, Repos: got}
	if s := task.ForgeScope(handbook, domain.ReadSet{}); s != domain.ScopeOf(grants[1].Actions) {
		t.Errorf("the handbook's scope is %v", s)
	}
	if s := task.ForgeScope(domain.Repo{Host: "github.com", Path: "example-org/secret"}, domain.ReadSet{}); !s.None() {
		t.Errorf("an ungranted repository's scope is %v", s)
	}
}

func TestARunOnAnotherRepositoryWithNoDotGrantsItNothing(t *testing.T) {
	started := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	handbook := domain.Repo{Host: "github.com", Path: "oursky/handbook"}
	got, err := domain.ResolveGrants([]domain.ForgeGrant{{Repo: handbook, Actions: []domain.ForgeAction{domain.ForgeRead}}}, started)
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.TaskRepo{{Repo: started}, {Repo: handbook, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("resolved %+v\nwant     %+v", got, want)
	}
}

func TestADotNamedLikeAnotherEntryIsRefusedAskingForAName(t *testing.T) {
	read := []domain.ForgeAction{domain.ForgeRead}
	ours := domain.Repo{Host: "github.com", Path: "oursky/handbook"}
	grants := []domain.ForgeGrant{{Here: true, Actions: read}, {Repo: ours, Actions: read}}
	_, err := domain.ResolveGrants(grants, domain.Repo{Host: "github.com", Path: "example-org/handbook"})
	if !errors.Is(err, domain.ErrBadTaskSpec) || !strings.Contains(err.Error(), "are both named handbook, and moor cannot tell them apart: ask for a name to grant both") {
		t.Fatalf("a run on example-org/handbook: %v", err)
	}
	if _, err := domain.ResolveGrants(grants, ours); err != nil {
		t.Fatalf("a run on the named entry itself: %v", err)
	}
}
