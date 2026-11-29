package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

var operatorImages = wire.Images{Box: "registry.example.org/box:7", Desk: "registry.example.org/desk:7", Relay: "registry.example.org/relay:7", Proxy: "registry.example.org/proxy:7"}

func startOn(t *testing.T, proto int) wire.TaskStart {
	t.Helper()
	k := newKeepRig(t)
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	k.h.c.cfg.Images = operatorImages
	k.h.proto = proto
	ctx := context.Background()
	if _, err := k.svc.StartByPerson(ctx, task.StartInput{ID: "t1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	out, err := k.svc.Report(ctx, "t1", task.Report{Kind: task.SlotTaken, Runner: "r1"})
	if err != nil {
		t.Fatal(err)
	}
	k.h.start(ctx, out.Task)
	if len(k.link.starts) != 1 {
		t.Fatalf("%d starts sent, want 1", len(k.link.starts))
	}
	return k.link.starts[0]
}

func TestAStartNamesTheOperatorsImagesToARunnerThatReadsThem(t *testing.T) {
	if got := startOn(t, wire.ProtoImages).Images; got == nil || *got != operatorImages {
		t.Fatalf("the start named %+v, want %+v", got, operatorImages)
	}
}

func TestAStartToARunnerOfTheOlderProtocolCarriesNoImages(t *testing.T) {
	if got := startOn(t, wire.MinProto).Images; got != nil {
		t.Fatalf("an older runner refuses a field it does not know, so the start must not carry %+v", got)
	}
}
