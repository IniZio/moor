package e2e

import (
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// mia pushes to shop-web; ben reads shop-web and pushes to docs-site; cy reaches docs-site only.
const (
	benUser = "3002:ben:Ben Example:example-org/shop-web:read,example-org/docs-site"
	cyUser  = "3003:cy:Cy Example:example-org/docs-site"
	benLine = "You can read example-org/shop-web but not push to it, so you cannot start tasks on it."
)

var startedID = regexp.MustCompile(`"id":"(\d+)"`)

func TestTwoPeopleSeeAndStartTasksOnlyAsTheirForgeAccountsReach(t *testing.T) {
	rig := startSignIn(t, "github", "-user", benUser, "-user", cyUser, "-installed", "example-org/docs-site")
	mia, ben, cy := rig.visitor(t), rig.visitor(t), rig.visitor(t)
	for v, login := range map[*visitor]string{mia: "mia", ben: "ben", cy: "cy"} {
		if done := v.signIn(login); done.status != http.StatusOK {
			t.Fatalf("%s signs in: %d %s", login, done.status, done.body)
		}
	}
	id := startOnShopWeb(t, rig, mia)
	task := `"id":"` + id + `"`
	page := ben.get("/tasks/" + id)
	stop := ben.send(http.MethodPost, "/api/tasks/"+id+"/stop", url.Values{})
	start := ben.send(http.MethodPost, "/api/tasks", url.Values{"repository": {"example-org/shop-web"}, "prompt": {"go"}})
	link := cy.get("/tasks/" + id)
	for what, ok := range map[string]bool{
		"ben sees mia's task":                    strings.Contains(ben.get("/api/tasks").body, task),
		"ben's run page has the line, no Cancel": page.status == http.StatusOK && strings.Contains(page.body, benLine) && !strings.Contains(page.body, ">Cancel</button>"),
		"ben's cancel is refused":                stop.status == http.StatusForbidden && strings.Contains(stop.body, benLine),
		"ben's start on shop-web is refused":     start.status == http.StatusForbidden && strings.Contains(start.body, benLine),
		"cy sees no task on shop-web":            !strings.Contains(cy.get("/api/tasks").body, task),
		"cy's link to it does not exist":         link.status == http.StatusNotFound && strings.Contains(link.body, "This page does not exist."),
	} {
		if !ok {
			t.Error(what + ": no")
		}
	}
}

func startOnShopWeb(t *testing.T, rig *signInRig, v *visitor) string {
	t.Helper()
	key, err := os.ReadFile(rig.key)
	must(t, err)
	if set := v.send(http.MethodPut, "/api/settings/secrets/github/private_key", url.Values{"value": {string(key)}}); set.status != http.StatusOK {
		t.Fatalf("set the App key: %d %s", set.status, set.body)
	}
	doc := "credentials:\n  github:\n    github_app:\n      app_id: 17\n      api_url: " + rig.fake + "/\n"
	if saved := v.send(http.MethodPut, "/api/settings", url.Values{"base": {"0"}, "text": {doc}}, "HX-Request", "true"); saved.status != http.StatusOK {
		t.Fatalf("save the settings: %d %s", saved.status, saved.body)
	}
	var started seen
	eventually(t, 30*time.Second, "a task started on shop-web", func() bool {
		started = v.send(http.MethodPost, "/api/tasks", url.Values{"repository": {"example-org/shop-web"}, "prompt": {"Add a coupon field"}})
		return started.status == http.StatusCreated
	})
	return startedID.FindStringSubmatch(started.body)[1]
}
