package proxy

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// home is where the proxy's task reaches the portal's task-scope routes, the publish, skills, MCP, repo spec and box routes,
// which get the task token in place of the placeholder the desk holds. boxes is the prefix of the routes of one Box.
// posts are the routes that get it on a POST alone: the launcher's note that the declared tool did not start.
type home struct {
	host   string
	port   int
	routes []string
	posts  []string
	boxes  string
}

// homeOf is the portal's task-scope routes of the task, or nil when the proxy holds no task token.
func homeOf(cfg Config) *home {
	u, err := url.Parse(cfg.Portal)
	if cfg.TaskToken == "" || err != nil || u.Hostname() == "" {
		return nil
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		port = 80
		if u.Scheme == "https" {
			port = 443
		}
	}
	prefix := strings.TrimRight(u.EscapedPath(), "/") + "/internal/tasks/" + url.PathEscape(cfg.Task)
	routes := []string{prefix + "/results", prefix + "/skills", prefix + "/mcp", prefix + "/repo-spec", prefix + "/box", prefix + "/boxes"}
	return &home{host: strings.ToLower(u.Hostname()), port: port, routes: routes, posts: []string{prefix + "/tool-not-started"}, boxes: prefix + "/boxes/"}
}

// is is true when host and port are the portal's.
func (h *home) is(host string, port int) bool {
	return h != nil && h.host == host && h.port == port
}

// has is true when a request of method to path is one of the task's task-scope routes.
func (h *home) has(method, path string) bool {
	name, isBox := strings.CutPrefix(path, h.boxes)
	return slices.Contains(h.routes, path) || method == http.MethodPost && slices.Contains(h.posts, path) || isBox && name != "" && !strings.Contains(name, "/")
}
