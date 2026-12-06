package main

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// A Try's page names what the arms' start records differ in, when they differ in the settings version or in an image,
// and says nothing when they match.
func TestATryPageNamesTheSettingsVersionAndImagesTheArmsStartedWithOnlyWhenTheyDiffer(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	cand, err := r.git.Commit("tighter-prompt", map[string]string{depFile: strings.Replace(dependencySpec, "Check the dependencies.", "Check the dependencies, majors first.", 1), prSpecFile: evidenceSpec})
	if err != nil {
		t.Fatal(err)
	}
	mia := r.as(homeWriter)
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
	_, db := r.app.tasks()
	images := func(desk, proxy string) domain.LockImages {
		return domain.LockImages{Box: "box-1", Desk: desk, Relay: "relay-1", Proxy: proxy}
	}
	same := domain.Lock{Settings: "v3 sha256:0a0a0a0a0a0a", Images: images("desk-1", "proxy-1")}
	other := func(change func(*domain.Lock)) domain.Lock {
		l := same
		change(&l)
		return l
	}
	for i, c := range []struct {
		base       domain.Lock
		has, lacks []string
	}{
		{
			other(func(l *domain.Lock) { l.Settings = "v4 sha256:1b1b1b1b1b1b" }),
			[]string{"did not start on the same settings", "v3 for the candidate and v4 for the baseline"},
			[]string{"image"},
		},
		{
			other(func(l *domain.Lock) { l.Images = images("desk-2", "proxy-2") }),
			[]string{"did not start on the same desk image", "desk-1 for the candidate and desk-2 for the baseline", "did not start on the same proxy image", "proxy-1 for the candidate and proxy-2 for the baseline"},
			[]string{"same settings", "same box image", "same relay image"},
		},
		{same, nil, []string{"did not start on the same"}},
	} {
		before := r.ids()
		mia.call(req{method: http.MethodPost, path: "/api/tries", json: true, body: `{"spec":"Dependency check","cases":["example-org/shop-web"],"home_ref":"tighter-prompt"}`}).has(t, http.StatusCreated)
		byArm := armsOf(h, newIDs(before, r.ids()), domain.Commit(cand))
		for arm, l := range map[string]domain.Lock{"cand": same, "base": c.base} {
			if _, err := db.KeepLock(context.Background(), byArm[arm].ID, l); err != nil {
				t.Fatal(err)
			}
		}
		page := mia.call(get("", "/tries/"+strconv.Itoa(i+1)))
		page.has(t, http.StatusOK, append([]string{"Try #" + strconv.Itoa(i+1)}, c.has...)...)
		page.lacks(t, c.lacks...)
	}
}
