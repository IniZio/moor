package main

import (
	"context"
	"errors"
	"io"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/blobs"
	"github.com/IniZio/moor/internal/adapter/blobs/blobstest"
	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

const fakeSession = "folder: ~/.fake\nfiles: projects/*/{id}.jsonl\nid-file: /share/fake/session\n"

func fakeAgentFolder(g *rig) string {
	body := "{\"type\":\"user\",\"text\":\"made up\"}\n"
	g.host.Put("/usr/local/lib/harness/fake", "#!/bin/bash.real\nexec fake\n")
	g.host.Put("/usr/local/lib/harness/fake.session", fakeSession)
	g.host.Put("/usr/local/lib/harness/plain", "#!/bin/bash.real\nexec plain\n")
	g.host.Put("/share/fake/session", "5f0e2b19-made-up\n")
	g.host.Put("~/.fake/projects/-workspace/5f0e2b19-made-up.jsonl", body)
	g.host.Put("~/.fake/projects/-workspace/another.jsonl", "another session")
	g.host.Put("~/.fake/settings.json", "{}")
	return body
}

func TestASessionSaveSendsExactlyTheDeclaredFilesAndAnAgentThatDeclaresNoneSendsNothing(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	body := fakeAgentFolder(g)
	var got wire.SessionScanned
	if err := call(g.ctx, s, wire.KindSessionScan, wire.SessionScan{Fence: start.Fence, Harness: "fake"}, &got); err != nil {
		t.Fatal(err)
	}
	want := []wire.SharedFile{{Path: "projects/-workspace/5f0e2b19-made-up.jsonl", Size: int64(len(body)), SHA256: sumOf(body)}}
	if !reflect.DeepEqual(got.Files, want) {
		t.Fatalf("the scan found %+v, want %+v", got.Files, want)
	}
	if held := uploadSession(t, g, s, start.Fence, want[0]); held != body {
		t.Errorf("the store holds %q, want %q", held, body)
	}
	for _, harness := range []string{"plain", "gone"} {
		var none wire.SessionScanned
		if err := call(g.ctx, s, wire.KindSessionScan, wire.SessionScan{Fence: start.Fence, Harness: harness}, &none); err != nil || len(none.Files) != 0 {
			t.Errorf("a scan for %s found %+v, %v, want nothing and no error", harness, none.Files, err)
		}
	}
}

func uploadSession(t *testing.T, g *rig, s *link.Session, f wire.Fence, file wire.SharedFile) string {
	t.Helper()
	store, err := blobs.New(blobstest.StartStrict(t))
	if err != nil {
		t.Fatal(err)
	}
	var sum domain.BlobSum
	_ = sum.UnmarshalText([]byte(file.SHA256))
	key := domain.SessionBlobKey("t1", file.Path)
	up, err := store.PresignPut(context.Background(), key, file.Size, sum, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	put := wire.ResultPut{Path: file.Path, Size: file.Size, URL: up.URL, Header: up.Header}
	if err := call(g.ctx, s, wire.KindSessionUpload, wire.SessionUpload{Fence: f, Harness: "fake", Puts: []wire.ResultPut{put}}, nil); err != nil {
		t.Fatal(err)
	}
	r, err := store.Get(context.Background(), key, domain.BlobRange{})
	if err != nil {
		t.Fatalf("the store holds no session: %v", err)
	}
	defer func() { _ = r.Close() }()
	held, _ := io.ReadAll(r)
	return string(held)
}

func TestASessionIDThatNamesAPathIsRefused(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	fakeAgentFolder(g)
	g.host.Put("/share/fake/session", "../../keys/desk")
	err := call(g.ctx, s, wire.KindSessionScan, wire.SessionScan{Fence: start.Fence, Harness: "fake"}, &wire.SessionScanned{})
	var refused *wire.Error
	if !errors.As(err, &refused) || refused.Code != wire.CodeRefused {
		t.Fatalf("a scan by the id %q gave %v, want a refusal", "../../keys/desk", err)
	}
}
