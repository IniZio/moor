package settings_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestASaveTellsOfEachRepositoryTheNewVersionAllowsAndTheOneBeforeDidNot(t *testing.T) {
	f := newFixture(reversingSealer{})
	var told [][]domain.Repo
	f.svc.OnJoined(func(repos []domain.Repo) { told = append(told, repos) })
	shop, api := domain.Repo{Host: "github.com", Path: "acme/shop"}, domain.Repo{Host: "github.com", Path: "acme/api"}

	f.save(t, 0, "repo github.com/acme/shop\n")
	f.save(t, 1, "repo github.com/acme/shop\nrepo github.com/acme/api\n")
	f.save(t, 2, "repo github.com/acme/api\n")
	f.save(t, 3, "repo github.com/acme/api\n")
	f.save(t, 3, "repo github.com/acme/api\nrepo github.com/acme/shop\n")
	want := [][]domain.Repo{{shop}, {api}, {shop}}
	if !reflect.DeepEqual(told, want) {
		t.Errorf("told %v, want %v: only a save that adds a repository tells, and only of the ones it adds", told, want)
	}
}

func TestASaveThatFailsTellsNoOneOfJoinedRepositories(t *testing.T) {
	f := newFixture(reversingSealer{})
	told := 0
	f.svc.OnJoined(func([]domain.Repo) { told++ })
	if _, err := f.svc.Save(context.Background(), domain.SettingsSave{Base: 0, Text: "bad\nrepo github.com/acme/shop\n"}); err == nil {
		t.Fatal("a bad document saved")
	}
	if _, err := f.svc.Save(context.Background(), domain.SettingsSave{Base: 5, Text: "repo github.com/acme/shop\n"}); err == nil {
		t.Fatal("a stale save went through")
	}
	if told != 0 {
		t.Errorf("told %d times of a save that did not happen", told)
	}
}
