package domain_test

import (
	"reflect"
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
	got := domain.ResolveGrants(grants, started)
	want := []domain.TaskRepo{
		{Repo: started, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}},
		{Repo: handbook, Actions: []domain.ForgeAction{domain.ForgeRead}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("resolved %+v\nwant     %+v", got, want)
	}
	task := domain.Task{ID: "1", Repo: started, Repos: got}
	if s := task.ForgeScope(handbook); s != domain.ScopeOf(grants[1].Actions) {
		t.Errorf("the handbook's scope is %v", s)
	}
	if s := task.ForgeScope(domain.Repo{Host: "github.com", Path: "example-org/secret"}); !s.None() {
		t.Errorf("an ungranted repository's scope is %v", s)
	}
}

func TestARunOnAnotherRepositoryWithNoDotGrantsItNothing(t *testing.T) {
	started := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	handbook := domain.Repo{Host: "github.com", Path: "oursky/handbook"}
	got := domain.ResolveGrants([]domain.ForgeGrant{{Repo: handbook, Actions: []domain.ForgeAction{domain.ForgeRead}}}, started)
	want := []domain.TaskRepo{{Repo: started}, {Repo: handbook, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("resolved %+v\nwant     %+v", got, want)
	}
}
