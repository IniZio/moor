package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

func TestTheStartCarriesTheTasksHarness(t *testing.T) {
	for _, c := range []struct{ named, want string }{{"cursor", "cursor"}, {"", domain.DefaultHarness}} {
		k := newKeepRig(t)
		k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
		ctx := context.Background()
		in := task.StartInput{ID: "t1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann", Harness: c.named}
		if _, err := k.svc.StartByPerson(ctx, in); err != nil {
			t.Fatal(err)
		}
		out, err := k.svc.Report(ctx, "t1", task.Report{Kind: task.SlotTaken, Runner: "r1"})
		if err != nil {
			t.Fatal(err)
		}
		k.h.start(ctx, out.Task)
		if len(k.link.starts) != 1 || k.link.starts[0].Harness != c.want {
			t.Errorf("task named %q: starts %+v, want harness %q", c.named, k.link.starts, c.want)
		}
	}
}
