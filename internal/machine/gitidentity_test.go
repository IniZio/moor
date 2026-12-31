package machine

import (
	"context"
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func TestAStartCarriesTheGitIdentityOfWhoStartedTheTask(t *testing.T) {
	k := newKeepRig(t)
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	k.h.c.cfg.Logins = func(_ context.Context, keys []domain.Person) (map[domain.Person]string, error) {
		return map[domain.Person]string{"github.com/1234567": "kai-w"}, nil
	}
	k.h.c.cfg.Names = func(_ context.Context, keys []domain.Person) (map[domain.Person]string, error) {
		return map[domain.Person]string{"kai@example.org": "Kai Wong"}, nil
	}
	k.h.c.cfg.AppSlug = func(context.Context) string { return "moor-app" }
	for _, c := range []struct {
		name string
		by   domain.Person
		want *wire.GitIdentity
	}{
		{"a person signed in with GitHub", "github.com/1234567", &wire.GitIdentity{Name: "kai-w", Email: "1234567+kai-w@users.noreply.github.com"}},
		{"a person signed in through the organisation's sign-in", "kai@example.org", &wire.GitIdentity{Name: "Kai Wong", Email: "kai@example.org"}},
		{"an organisation person whose sign-in gave no name", "mia@example.org", &wire.GitIdentity{Name: "mia", Email: "mia@example.org"}},
		{"an event", domain.EventPerson("github"), &wire.GitIdentity{Name: "moor-app[bot]", Email: "moor-app[bot]@users.noreply.github.com"}},
		{"a GitHub account that never signed in here", "github.com/99", nil},
		{"a name a sign-in header gave", "kai", nil},
		{"a service", domain.ServicePerson("agent"), nil},
	} {
		task := domain.Task{ID: "t1", StartedBy: c.by}
		if got := k.h.startOf(context.Background(), task).Git; !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: the start's identity is %+v, want %+v", c.name, got, c.want)
		}
		if got := k.h.freshSpec(context.Background(), task).Git; !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: the Box's identity is %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestAnEventTaskHasNoGitIdentityWhileTheAppHasNoName(t *testing.T) {
	k := newKeepRig(t)
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	k.h.c.cfg.AppSlug = func(context.Context) string { return "" }
	if got := k.h.startOf(context.Background(), domain.Task{ID: "t1", StartedBy: domain.EventPerson("github")}).Git; got != nil {
		t.Errorf("the start's identity is %+v, want none", got)
	}
}
