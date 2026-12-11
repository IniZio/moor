package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/blobs"
	"github.com/IniZio/moor/internal/adapter/blobs/blobstest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func sumOf(body string) string {
	s := sha256.Sum256([]byte(body))
	return hex.EncodeToString(s[:])
}

// presigned gives each file scanned the address the store takes it at, as the portal does for the publish tool.
func presigned(t *testing.T, store *blobs.Store, scanned wire.ResultScanned) []wire.ResultPut {
	t.Helper()
	var puts []wire.ResultPut
	for _, f := range scanned.Files {
		var sum domain.BlobSum
		if err := sum.UnmarshalText([]byte(f.SHA256)); err != nil {
			t.Fatal(err)
		}
		up, err := store.PresignPut(context.Background(), domain.ResultBlobKey("t1", sum), f.Size, sum, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		puts = append(puts, wire.ResultPut{Path: f.Path, Size: f.Size, URL: up.URL, Header: up.Header})
	}
	return puts
}

func TestAScanListsTheDesksFilesAndAnUploadPutsEachInTheBlobStore(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	page, shot := "<img src=shots/a.png>", "PNG bytes"
	g.host.Put("/share/page/index.html", page)
	g.host.Put("/share/page/shots/a.png", shot)
	g.host.Put("/share/other.txt", "not this")
	var got wire.ResultScanned
	if err := call(g.ctx, s, wire.KindResultScan, wire.ResultScan{Fence: start.Fence, Path: "/share/page"}, &got); err != nil {
		t.Fatal(err)
	}
	want := wire.ResultScanned{Dir: "/share/page", Files: []wire.SharedFile{
		{Path: "index.html", Size: int64(len(page)), SHA256: sumOf(page)}, {Path: "shots/a.png", Size: int64(len(shot)), SHA256: sumOf(shot)},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("scanned %+v, want %+v", got, want)
	}
	store, err := blobs.New(blobstest.StartStrict(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := call(g.ctx, s, wire.KindResultUpload, wire.ResultUpload{Fence: start.Fence, Dir: got.Dir, Puts: presigned(t, store, got)}, nil); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{page, shot} {
		var sum domain.BlobSum
		_ = sum.UnmarshalText([]byte(sumOf(body)))
		r, err := store.Get(context.Background(), domain.ResultBlobKey("t1", sum), domain.BlobRange{})
		if err != nil {
			t.Fatalf("the store holds no %q: %v", body, err)
		}
		held, _ := io.ReadAll(r)
		_ = r.Close()
		if string(held) != body {
			t.Errorf("the store holds %q, want %q", held, body)
		}
	}
}

func TestAnUploadOfAFileThatChangedSinceItsScanIsRefusedNamingIt(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	g.host.Put("/share/page/index.html", "first")
	var got wire.ResultScanned
	if err := call(g.ctx, s, wire.KindResultScan, wire.ResultScan{Fence: start.Fence, Path: "/share/page/index.html"}, &got); err != nil {
		t.Fatal(err)
	}
	if got.Dir != "/share/page" || len(got.Files) != 1 || got.Files[0].Path != "index.html" {
		t.Fatalf("a scan of one file gave %+v", got)
	}
	store, err := blobs.New(blobstest.StartStrict(t))
	if err != nil {
		t.Fatal(err)
	}
	puts := presigned(t, store, got)
	g.host.Put("/share/page/index.html", "later")
	err = call(g.ctx, s, wire.KindResultUpload, wire.ResultUpload{Fence: start.Fence, Dir: got.Dir, Puts: puts}, nil)
	var refused *wire.Error
	if !errors.As(err, &refused) || refused.Code != wire.CodeRefused || !strings.Contains(refused.Msg, "/share/page/index.html") {
		t.Fatalf("the upload of a changed file gave %v, want a refusal naming it", err)
	}
}

func TestAScanOutsideTheShareOrOfAnotherLaunchIsRefused(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	g.host.Put("/share/page/index.html", "page")
	stale := start.Fence
	stale.Gen++
	for name, scan := range map[string]wire.ResultScan{
		"outside the share": {Fence: start.Fence, Path: "/keys/desk"},
		"another launch":    {Fence: stale, Path: "/share/page"},
	} {
		err := call(g.ctx, s, wire.KindResultScan, scan, &wire.ResultScanned{})
		var refused *wire.Error
		if !errors.As(err, &refused) || refused.Code != wire.CodeRefused {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}
}

// A scan has 10 minutes on the desk, and the upload of a file a minute and a second for each MiB of it.
func TestAScanAndAnUploadEachEndAtADeadlineOnTheDesk(t *testing.T) {
	g := rigWithin(t, time.Hour)
	s, stop := g.startFake()
	defer stop()
	start := lazyStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	shot := strings.Repeat("x", 3<<20)
	g.host.Put("/share/page/shot.png", shot)
	var got wire.ResultScanned
	asked := time.Now()
	if err := call(g.ctx, s, wire.KindResultScan, wire.ResultScan{Fence: start.Fence, Path: "/share/page"}, &got); err != nil {
		t.Fatal(err)
	}
	if end := g.host.Deadline("/share/page"); end.Before(asked.Add(10*time.Minute)) || end.After(time.Now().Add(10*time.Minute)) {
		t.Errorf("the scan's deadline is %v, want 10 minutes after it was asked at %v", end, asked)
	}
	store, err := blobs.New(blobstest.StartStrict(t))
	if err != nil {
		t.Fatal(err)
	}
	asked = time.Now()
	if err := call(g.ctx, s, wire.KindResultUpload, wire.ResultUpload{Fence: start.Fence, Dir: got.Dir, Puts: presigned(t, store, got)}, nil); err != nil {
		t.Fatal(err)
	}
	if end := g.host.Deadline("/share/page/shot.png"); end.Before(asked.Add(63*time.Second)) || end.After(time.Now().Add(63*time.Second)) {
		t.Errorf("the upload's deadline is %v, want 63 s after it was asked at %v", end, asked)
	}
}

// Files sent side by side share the line, so each has the time all their bytes may take. One refused ends the publish
// with its own name, not with that of a file it cut short.
func TestUploadsSideBySideShareADeadlineAndNameTheFileRefused(t *testing.T) {
	g := rigWithin(t, time.Hour)
	s, stop := g.startFake()
	defer stop()
	start := lazyStart("t1")
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		g.host.Put(fmt.Sprintf("/share/page/%02d.png", i), strings.Repeat(strconv.Itoa(i%10), 1<<20))
	}
	var got wire.ResultScanned
	if err := call(g.ctx, s, wire.KindResultScan, wire.ResultScan{Fence: start.Fence, Path: "/share/page"}, &got); err != nil {
		t.Fatal(err)
	}
	store, err := blobs.New(blobstest.StartStrict(t))
	if err != nil {
		t.Fatal(err)
	}
	upload := wire.ResultUpload{Fence: start.Fence, Dir: got.Dir, Puts: presigned(t, store, got)}
	asked := time.Now()
	if err := call(g.ctx, s, wire.KindResultUpload, upload, nil); err != nil {
		t.Fatal(err)
	}
	if end := g.host.Deadline("/share/page/00.png"); end.Before(asked.Add(80*time.Second)) || end.After(time.Now().Add(80*time.Second)) {
		t.Errorf("the deadline of one of 20 files of 1 MiB is %v, want 80 s after %v", end, asked)
	}
	g.host.Put("/share/page/07.png", strings.Repeat("x", 1<<20))
	err = call(g.ctx, s, wire.KindResultUpload, upload, nil)
	var refused *wire.Error
	if !errors.As(err, &refused) || refused.Code != wire.CodeRefused || !strings.Contains(refused.Msg, "/share/page/07.png") {
		t.Fatalf("the upload with a changed file gave %v, want a refusal naming 07.png", err)
	}
}

// An upload that fails names the blob store's host and never the signed address, which grants the PUT until it expires.
func TestAFailedUploadNamesTheHostAndNeverTheSignedAddress(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	g.host.Put("/share/page/index.html", "page")
	put := wire.ResultPut{Path: "index.html", Size: 4, URL: "http://127.0.0.1:1/moor/r/t1/x?X-Amz-Signature=sig-secret&X-Amz-Credential=cred-secret"}
	err := call(g.ctx, s, wire.KindResultUpload, wire.ResultUpload{Fence: start.Fence, Dir: "/share/page", Puts: []wire.ResultPut{put}}, nil)
	if err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "X-Amz") || !strings.Contains(err.Error(), "127.0.0.1:1") {
		t.Fatalf("the failed upload said %v, want the host and no part of the signed address", err)
	}
}
