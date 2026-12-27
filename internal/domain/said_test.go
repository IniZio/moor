package domain_test

import (
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const (
	kai domain.Person = "kai@example.com"
	mei domain.Person = "mei@example.com"
)

func TestRouteSaid(t *testing.T) {
	t.Parallel()
	shop := domain.Repo{Host: "github.com", Path: "oursky/shop-web"}
	api := domain.Repo{Host: "github.com", Path: "oursky/shop-api"}
	running := &domain.Thread{Task: "t-7", StartedBy: kai}
	waiting := &domain.Thread{StartedBy: kai, Line: &domain.MessageData{Origin: &domain.Origin{Account: "Kai"}}}
	cases := []struct {
		name   string
		thread *domain.Thread
		said   domain.Said
		want   domain.Route
	}{
		{"a thread with a task hears the line", running, domain.Said{By: kai}, domain.Route{Kind: domain.RouteHear, Task: "t-7"}},
		{"a thread with a task hears another member", running, domain.Said{By: mei}, domain.Route{Kind: domain.RouteHear, Task: "t-7"}},
		{"a thread with a task hears it though the line names a repository", running, domain.Said{Named: &api}, domain.Route{Kind: domain.RouteHear, Task: "t-7"}},
		{"a line that names a repository starts on it", nil, domain.Said{Named: &shop, Channel: []domain.Repo{api}}, domain.Route{Kind: domain.RouteStart, Repo: shop}},
		{"a thread still asking which repository starts on a named one", waiting, domain.Said{By: kai, Named: &api}, domain.Route{Kind: domain.RouteStart, Repo: api}},
		{"a waiting thread refuses a new try by another member", waiting, domain.Said{By: mei, Named: &api}, domain.Route{Kind: domain.RouteRefuse, Why: "Only Kai can pick: the task runs on Kai's key."}},
		{"a channel with one repository starts on it", nil, domain.Said{Channel: []domain.Repo{shop}}, domain.Route{Kind: domain.RouteStart, Repo: shop}},
		{"a channel with several repositories starts on no repository of its own among them", nil, domain.Said{Channel: []domain.Repo{shop, api}}, domain.Route{Kind: domain.RouteThread, Choices: []domain.Repo{shop, api}}},
		{"a channel's one marked repository starts a new thread with no card", nil, domain.Said{Channel: []domain.Repo{shop, api}, Default: []domain.Repo{api}}, domain.Route{Kind: domain.RouteStart, Repo: api}},
		{"a channel with two marked repositories starts on no repository of its own among its repositories", nil, domain.Said{Channel: []domain.Repo{shop, api}, Default: []domain.Repo{shop, api}}, domain.Route{Kind: domain.RouteThread, Choices: []domain.Repo{shop, api}}},
		{"a thread still asking starts on no repository of its own at the starter's next try", waiting, domain.Said{By: kai, Channel: []domain.Repo{shop, api}}, domain.Route{Kind: domain.RouteThread, Choices: []domain.Repo{shop, api}}},
		{"a marked repository gives way to the repository the line names", nil, domain.Said{Named: &shop, Channel: []domain.Repo{shop, api}, Default: []domain.Repo{api}}, domain.Route{Kind: domain.RouteStart, Repo: shop}},
		{"a thread with a task hears the line though the channel has a default", running, domain.Said{Channel: []domain.Repo{shop, api}, Default: []domain.Repo{api}}, domain.Route{Kind: domain.RouteHear, Task: "t-7"}},
		{"a thread still asking starts on the channel's default at the starter's next try", waiting, domain.Said{By: kai, Channel: []domain.Repo{shop, api}, Default: []domain.Repo{shop}}, domain.Route{Kind: domain.RouteStart, Repo: shop}},
		{"a channel no repository names starts on no repository of its own with no choices", nil, domain.Said{}, domain.Route{Kind: domain.RouteThread}},
		{"a thread still waiting starts on no repository of its own at the starter's next try, as no repository names the channel", waiting, domain.Said{By: kai}, domain.Route{Kind: domain.RouteThread}},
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

func TestRoutePick(t *testing.T) {
	t.Parallel()
	shop := domain.Repo{Host: "github.com", Path: "oursky/shop-web"}
	waiting := &domain.Thread{StartedBy: kai, Line: &domain.MessageData{Origin: &domain.Origin{Account: "Kai"}}}
	started := &domain.Thread{Task: "t-7", StartedBy: kai, Line: &domain.MessageData{Origin: &domain.Origin{Account: "Kai"}}}
	cases := []struct {
		name   string
		thread *domain.Thread
		pick   domain.Pick
		want   domain.Route
	}{
		{"the starter's press starts", waiting, domain.Pick{By: kai, Repo: shop}, domain.Route{Kind: domain.RouteStart, Repo: shop}},
		{"another member's press is refused with the starter's name", waiting, domain.Pick{By: mei, Repo: shop}, domain.Route{Kind: domain.RouteRefuse, Why: "Only Kai can pick: the task runs on Kai's key."}},
		{"a press by no member is refused", waiting, domain.Pick{Repo: shop}, domain.Route{Kind: domain.RouteRefuse, Why: domain.SaidNotMember}},
		{"a second press after the start starts nothing", started, domain.Pick{By: kai, Repo: shop}, domain.Route{Kind: domain.RouteRefuse, Why: "task t-7 already started", Task: "t-7"}},
		{"another member's press after the start hears the same sentence", started, domain.Pick{By: mei, Repo: shop}, domain.Route{Kind: domain.RouteRefuse, Why: "Only Kai can pick: the task runs on Kai's key."}},
		{"a press in no thread starts nothing", nil, domain.Pick{By: kai, Repo: shop}, domain.Route{Kind: domain.RouteRefuse, Why: "no thread asked which repository"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := domain.RoutePick(c.thread, c.pick); !reflect.DeepEqual(got, c.want) {
				t.Errorf("RoutePick = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestASaidLineIsNamedByItsDeliverySoAResendIsTheSameLine(t *testing.T) {
	t.Parallel()
	s := domain.Said{By: kai, Name: "Kai", Text: "fix it", Ref: "C1/1.0/1.0", URL: "https://x.slack.com/archives/C1/p10"}
	got := s.Line("EvONE")
	want := domain.MessageData{
		Role: domain.RolePerson, By: kai, Text: "fix it", Source: domain.SourceTyped, ID: "slack-EvONE",
		Origin: &domain.Origin{Surface: "Slack", Account: "Kai", Ref: "C1/1.0/1.0", URL: "https://x.slack.com/archives/C1/p10"},
	}
	if !reflect.DeepEqual(got, want) || got.Writer() != "Kai on Slack" {
		t.Errorf("line %+v (writer %q), want %+v written by Kai on Slack", got, got.Writer(), want)
	}
}
