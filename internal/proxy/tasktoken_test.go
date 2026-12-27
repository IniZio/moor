package proxy_test

import (
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/proxy"
)

const taskToken = "task.synthetic-5d1e"

func TestTheDeskProxyAddsTheTaskTokenOnlyToItsTasksPortalRoutes(t *testing.T) {
	g := newRig(t, policy(1), func(c *proxy.Config) { c.TaskToken = taskToken })
	g.portal.set(policy(2, rule("portal", hostPort(g.home), "*")))
	waitFor(t, "the portal rule", func() bool {
		resp, _ := do(t, g.client, http.MethodPost, g.home.URL+"/internal/tasks/8/results", nil)
		return resp.StatusCode == http.StatusCreated
	})
	placeholder := http.Header{"Authorization": {"Bearer moor-placeholder-task"}}
	for _, path := range []string{"/internal/tasks/7/results", "/internal/tasks/8/results", "/api/tasks/7/input", "/internal/tasks/7/skills", "/internal/tasks/8/skills", "/internal/tasks/7/mcp", "/internal/tasks/8/mcp", "/internal/tasks/7/asks", "/internal/tasks/7/asks/supersede", "/internal/tasks/8/asks/supersede", "/internal/tasks/7/boxes", "/internal/tasks/7/boxes/web", "/internal/tasks/7/boxes/web/x", "/internal/tasks/8/boxes/web"} {
		if resp, _ := do(t, g.client, http.MethodPost, g.home.URL+path, placeholder); resp.StatusCode != http.StatusCreated {
			t.Fatalf("%s: %s", path, resp.Status)
		}
	}
	g.portal.mu.Lock()
	defer g.portal.mu.Unlock()
	want := map[string]string{
		"/internal/tasks/7/results":        "Bearer " + taskToken,
		"/internal/tasks/8/results":        "Bearer moor-placeholder-task",
		"/api/tasks/7/input":               "Bearer moor-placeholder-task",
		"/internal/tasks/7/skills":         "Bearer " + taskToken,
		"/internal/tasks/8/skills":         "Bearer moor-placeholder-task",
		"/internal/tasks/7/mcp":            "Bearer " + taskToken,
		"/internal/tasks/8/mcp":            "Bearer moor-placeholder-task",
		"/internal/tasks/7/asks":           "Bearer moor-placeholder-task",
		"/internal/tasks/7/asks/supersede": "Bearer moor-placeholder-task",
		"/internal/tasks/8/asks/supersede": "Bearer moor-placeholder-task",
		"/internal/tasks/7/boxes":          "Bearer " + taskToken,
		"/internal/tasks/7/boxes/web":      "Bearer " + taskToken,
		"/internal/tasks/7/boxes/web/x":    "Bearer moor-placeholder-task",
		"/internal/tasks/8/boxes/web":      "Bearer moor-placeholder-task",
	}
	for path, auth := range want {
		if got := g.portal.calls[path]; got != auth {
			t.Errorf("%s reached the portal with %q, want %q", path, got, auth)
		}
	}
}

func TestTheDeskProxyAddsTheTaskTokenToItsTasksRepoSpecRead(t *testing.T) {
	g := newRig(t, policy(1), func(c *proxy.Config) { c.TaskToken = taskToken })
	g.portal.set(policy(2, rule("portal", hostPort(g.home), "*")))
	placeholder := http.Header{"Authorization": {"Bearer moor-placeholder-task"}}
	waitFor(t, "the portal rule", func() bool {
		resp, _ := do(t, g.client, http.MethodGet, g.home.URL+"/internal/tasks/7/repo-spec", placeholder)
		return resp.StatusCode == http.StatusCreated
	})
	if resp, _ := do(t, g.client, http.MethodGet, g.home.URL+"/internal/tasks/8/repo-spec", placeholder); resp.StatusCode != http.StatusCreated {
		t.Fatalf("another task's repo spec: %s", resp.Status)
	}
	g.portal.mu.Lock()
	defer g.portal.mu.Unlock()
	for path, auth := range map[string]string{"/internal/tasks/7/repo-spec": "Bearer " + taskToken, "/internal/tasks/8/repo-spec": "Bearer moor-placeholder-task"} {
		if got := g.portal.calls[path]; got != auth {
			t.Errorf("%s reached the portal with %q, want %q", path, got, auth)
		}
	}
}

// The launcher's tool note gets the task token on its own task's route, as a POST, and on nothing wider.
func TestTheDeskProxyGivesTheTaskTokenToItsOwnToolNotePostOnly(t *testing.T) {
	g := newRig(t, policy(1), func(c *proxy.Config) { c.TaskToken = taskToken })
	g.portal.set(policy(2, rule("portal", hostPort(g.home), "*")))
	placeholder := http.Header{"Authorization": {"Bearer moor-placeholder-task"}}
	waitFor(t, "the portal rule", func() bool {
		resp, _ := do(t, g.client, http.MethodPost, g.home.URL+"/internal/tasks/7/tool-not-started", placeholder)
		return resp.StatusCode == http.StatusCreated
	})
	auth := func(method, path string) string {
		if resp, _ := do(t, g.client, method, g.home.URL+path, placeholder); resp.StatusCode != http.StatusCreated {
			t.Fatalf("%s %s: %s", method, path, resp.Status)
		}
		g.portal.mu.Lock()
		defer g.portal.mu.Unlock()
		return g.portal.calls[path]
	}
	for _, c := range []struct{ method, path, want string }{
		{http.MethodPost, "/internal/tasks/7/tool-not-started", "Bearer " + taskToken},
		{http.MethodGet, "/internal/tasks/7/tool-not-started", "Bearer moor-placeholder-task"},
		{http.MethodPost, "/internal/tasks/8/tool-not-started", "Bearer moor-placeholder-task"},
		{http.MethodPost, "/internal/tasks/7/tool-not-started/x", "Bearer moor-placeholder-task"},
	} {
		if got := auth(c.method, c.path); got != c.want {
			t.Errorf("%s %s reached the portal with %q, want %q", c.method, c.path, got, c.want)
		}
	}
}

func TestAProxyWithoutATaskTokenLeavesThePortalCallAsItIs(t *testing.T) {
	g := newRig(t, policy(1))
	g.portal.set(policy(2, rule("portal", hostPort(g.home), "*")))
	placeholder := http.Header{"Authorization": {"Bearer moor-placeholder-task"}}
	waitFor(t, "the portal rule", func() bool {
		resp, _ := do(t, g.client, http.MethodPost, g.home.URL+"/internal/tasks/7/results", placeholder)
		return resp.StatusCode == http.StatusCreated
	})
	g.portal.mu.Lock()
	defer g.portal.mu.Unlock()
	if got := g.portal.calls["/internal/tasks/7/results"]; got != "Bearer moor-placeholder-task" {
		t.Errorf("the call reached the portal with %q", got)
	}
}

func TestTheDeskProxyGivesTheTaskTokenToItsOwnBoxStartOnly(t *testing.T) {
	g := newRig(t, policy(1), func(c *proxy.Config) { c.TaskToken = taskToken })
	g.portal.set(policy(2, rule("portal", hostPort(g.home), "*")))
	placeholder := http.Header{"Authorization": {"Bearer moor-placeholder-task"}}
	waitFor(t, "the portal rule", func() bool {
		resp, _ := do(t, g.client, http.MethodPost, g.home.URL+"/internal/tasks/7/box", placeholder)
		return resp.StatusCode == http.StatusCreated
	})
	if resp, _ := do(t, g.client, http.MethodPost, g.home.URL+"/internal/tasks/8/box", placeholder); resp.StatusCode != http.StatusCreated {
		t.Fatalf("another task's box: %s", resp.Status)
	}
	g.portal.mu.Lock()
	defer g.portal.mu.Unlock()
	for path, auth := range map[string]string{"/internal/tasks/7/box": "Bearer " + taskToken, "/internal/tasks/8/box": "Bearer moor-placeholder-task"} {
		if got := g.portal.calls[path]; got != auth {
			t.Errorf("%s reached the portal with %q, want %q", path, got, auth)
		}
	}
}
