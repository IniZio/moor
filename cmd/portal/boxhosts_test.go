package main

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestBoxHostsAreTheSavedLinesThatStand(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	bs, _ := h.reachOf(t, agedMaker(time.Minute))
	ctx := context.Background()
	if got, err := bs.BoxHosts(ctx, h.b.Key); err != nil || len(got) != 0 {
		t.Fatalf("a Box with no saved lines: %v, %v, want none", got, err)
	}
	text := "permissions:\n  hosts:\n    - api.example.com\n    - docs.example.org\n"
	w := domain.TaskSpecWrite{File: "box/" + string(h.b.Key), Text: text, By: "kai", At: time.Now()}
	if _, err := h.store.SaveTaskSpec(ctx, w); err != nil {
		t.Fatal(err)
	}
	got, err := bs.BoxHosts(ctx, h.b.Key)
	if err != nil || len(got) != 1 || got[0].Host.Host != "docs.example.org" {
		t.Fatalf("saved lines, one on a credentialed rule's host: %v, %v, want docs.example.org alone", got, err)
	}
}

func TestBoxHostsRefuseLinesThatDoNotRead(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	bs, _ := h.reachOf(t, agedMaker(time.Minute))
	w := domain.TaskSpecWrite{File: "box/" + string(h.b.Key), Text: "permissions: [", By: "kai", At: time.Now()}
	if _, err := h.store.SaveTaskSpec(context.Background(), w); err != nil {
		t.Fatal(err)
	}
	if _, err := bs.BoxHosts(context.Background(), h.b.Key); err == nil {
		t.Error("lines that do not parse were read")
	}
}
