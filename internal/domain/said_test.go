package domain_test

import (
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestRouteSaid(t *testing.T) {
	t.Parallel()
	shop := domain.Repo{Host: "github.com", Path: "oursky/shop-web"}
	api := domain.Repo{Host: "github.com", Path: "oursky/shop-api"}
	running := &domain.Thread{Task: "t-7"}
	waiting := &domain.Thread{}
	cases := []struct {
		name   string
		thread *domain.Thread
		said   domain.Said
		want   domain.Route
	}{
		{"a thread with a task hears the line", running, domain.Said{}, domain.Route{Kind: domain.RouteHear, Task: "t-7"}},
		{"a thread with a task hears it though the line names a repository", running, domain.Said{Named: &api}, domain.Route{Kind: domain.RouteHear, Task: "t-7"}},
		{"a line that names a repository starts on it", nil, domain.Said{Named: &shop, Channel: []domain.Repo{api}}, domain.Route{Kind: domain.RouteStart, Repo: shop}},
		{"a thread still asking which repository starts on a named one", waiting, domain.Said{Named: &api}, domain.Route{Kind: domain.RouteStart, Repo: api}},
		{"a channel with one repository starts on it", nil, domain.Said{Channel: []domain.Repo{shop}}, domain.Route{Kind: domain.RouteStart, Repo: shop}},
		{"a channel with several repositories asks which", nil, domain.Said{Channel: []domain.Repo{shop, api}}, domain.Route{Kind: domain.RouteAsk, Choices: []domain.Repo{shop, api}}},
		{"a channel no repository names asks among all", nil, domain.Said{}, domain.Route{Kind: domain.RouteAsk}},
		{"a thread still asking asks again", waiting, domain.Said{}, domain.Route{Kind: domain.RouteAsk}},
		{"a refused person is refused whatever the thread holds", running, domain.Said{Refused: "a guest account", Named: &shop}, domain.Route{Kind: domain.RouteRefuse, Why: "a guest account"}},
		{"a refused person with no thread is refused", nil, domain.Said{Refused: "a Slack Connect channel", Channel: []domain.Repo{shop}}, domain.Route{Kind: domain.RouteRefuse, Why: "a Slack Connect channel"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := domain.RouteSaid(c.thread, c.said); !reflect.DeepEqual(got, c.want) {
				t.Errorf("RouteSaid = %+v, want %+v", got, c.want)
			}
		})
	}
}
