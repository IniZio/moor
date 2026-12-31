package web

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func grantRow(host string, method domain.Method, path string) domain.BlockedRequest {
	return domain.BlockedRequest{Proxy: domain.BoxProxy, Host: host, Port: 443, Method: method, Path: path, Entry: string(method) + " " + path, Reason: domain.DenyHost}
}

func TestEachAllowChoiceSaysWhatItGrantsThenForWhom(t *testing.T) {
	shop := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	fromSpec := domain.Task{Repo: shop, Spec: &domain.Spec{Name: "Dependency check"}}
	prompt := domain.Task{Repo: shop}
	get, more := grantRow("fonts.example.com", "GET", "/css2"), grantRow("fonts.example.com", "GET", "/css3")
	post := grantRow("fonts.example.com", "POST", "/track")
	tunnel := get
	tunnel.Entry = domain.AnyText
	forge := grantRow("api.github.com", "GET", "/repos/example-org/shop-web")
	for _, tt := range []struct {
		action string
		rows   []domain.BlockedRequest
		task   domain.Task
		want   string
	}{
		{"allow_task", []domain.BlockedRequest{get}, fromSpec, "Only this request, for this task."},
		{"allow_task", []domain.BlockedRequest{get, more}, fromSpec, "Only these 2 requests, for this task."},
		{"allow_task", []domain.BlockedRequest{tunnel}, fromSpec, "Every request to fonts.example.com, for this task."},
		{"allow_repo", []domain.BlockedRequest{get}, fromSpec, "Only this request, for every task started on shop-web."},
		{"allow_repo", []domain.BlockedRequest{get, more, post}, fromSpec, "Only these 3 requests, for every task started on shop-web."},
		{"allow_task_spec", []domain.BlockedRequest{get, more}, fromSpec, "Every read on fonts.example.com, for every task from Dependency check. This task gets it now."},
		{"allow_task_spec", []domain.BlockedRequest{post}, fromSpec, "Every read on fonts.example.com, plus this request, for every task from Dependency check. This task gets it now."},
		{"allow_task_spec", []domain.BlockedRequest{get, post}, fromSpec, "Every read on fonts.example.com, plus this request, for every task from Dependency check. This task gets it now."},
		{"allow_task_spec", []domain.BlockedRequest{forge}, fromSpec, "Only this request, for every task from Dependency check. This task gets it now."},
		{"allow_box", []domain.BlockedRequest{get, more}, fromSpec, "Every read on fonts.example.com, for every task in this Box until it is deleted."},
		{"allow_box", []domain.BlockedRequest{post}, fromSpec, "Every read on fonts.example.com, plus this request, for every task in this Box until it is deleted."},
		{"allow_box", []domain.BlockedRequest{get, post}, fromSpec, "Every read on fonts.example.com, plus this request, for every task in this Box until it is deleted."},
		{"allow_box", []domain.BlockedRequest{forge}, fromSpec, "Only this request, for every task in this Box until it is deleted."},
		{"allow_box", []domain.BlockedRequest{get}, prompt, "Every read on fonts.example.com, for every task in this Box until it is deleted."},
	} {
		if got := grantSays(tt.action, tt.rows[0].Host, tt.rows, tt.task); got != tt.want {
			t.Errorf("%s over %d requests says %q, want %q", tt.action, len(tt.rows), got, tt.want)
		}
	}
}

func TestAnInboxHostRowSaysHowManyMoreItHoldsAndItsAllowCoversThemAll(t *testing.T) {
	task := domain.Task{ID: "13", Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Spec: &domain.Spec{Name: "Dependency check"}}
	one, two := grantRow("fonts.example.com", "GET", "/css2"), grantRow("fonts.example.com", "GET", "/css3")
	one.ID, two.ID, one.Task, two.Task = 1, 2, task.ID, task.ID
	scopes := []blockedScope{{"allow_repo", "This repository", "shop-web", domain.BlockedRequest.AllowsForRepo, func(int) bool { return true }}}
	hosts := domain.BlockedHosts([]domain.BlockedRequest{one, two})
	row := blockedHostRow(hosts[0], task, scopes)
	if row.More != "and 1 more" || len(row.Choices) != 1 || row.Choices[0].Says != "Only these 2 requests, for every task started on shop-web." {
		t.Errorf("a host of two requests draws %+v", row)
	}
	again := two
	again.ID, again.Task, again.Path, again.Entry = 3, "14", one.Path, one.Entry
	twice := blockedHostRow(domain.BlockedHosts([]domain.BlockedRequest{one, again})[0], task, scopes)
	if twice.More != "" || twice.Choices[0].Says != "Only this request, for every task started on shop-web." {
		t.Errorf("one request refused in two tasks draws %+v", twice)
	}
	alone := blockedHostRow(domain.BlockedHosts([]domain.BlockedRequest{one})[0], task, scopes)
	if alone.More != "" || alone.Choices[0].Says != "Only this request, for every task started on shop-web." {
		t.Errorf("a host of one request draws %+v", alone)
	}
}
