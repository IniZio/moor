package domain

import (
	"testing"
	"time"
)

func TestASightSeesItsSetAndTheZeroSightSeesAll(t *testing.T) {
	shop, docs := Repo{Host: "github.com", Path: "example-org/shop-web"}, Repo{Host: "github.com", Path: "example-org/docs-site"}
	at := time.Date(2026, 11, 30, 12, 40, 0, 0, time.UTC)
	s := SightOf(Reach{Repos: []RepoAccess{{Repo: shop}, {Repo: docs, Push: true}}, FetchedAt: at}, "GitHub", at)
	if !s.Sees(shop) || !s.Sees(docs) || s.Sees(Repo{Host: "github.com", Path: "example-org/legacy"}) {
		t.Error("the sight does not see exactly its set")
	}
	if s.Refusal(docs) != "" || s.Refusal(shop) != "You can read example-org/shop-web but not push to it, so you cannot start tasks on it." {
		t.Errorf("refusals: %q %q", s.Refusal(docs), s.Refusal(shop))
	}
	var all Sight
	if !all.Sees(shop) || all.Refusal(shop) != "" || all.StartRefusal(shop) != "" || all.Limited() {
		t.Error("the zero sight, a service's or the header's, does not see and change every repository")
	}
	old := SightOf(Reach{Repos: []RepoAccess{{Repo: docs, Push: true}}, FetchedAt: at, FailedAt: at.Add(time.Hour)}, "GitHub", at.Add(time.Hour))
	if old.Note() != "GitHub did not answer. Your repositories as of 12:40." || old.StartRefusal(docs) == "" || old.Refusal(docs) != "" {
		t.Errorf("an hour-old set: %q %q", old.Note(), old.StartRefusal(docs))
	}
}
