package machine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

type filesLink struct{ *execLink }

func (l *filesLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if op != wire.KindResultScan && op != wire.KindResultUpload {
		return l.execLink.Open(ctx, op, body, out)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sent = append(l.sent, body)
	if o, ok := out.(*wire.ResultScanned); ok {
		*o = wire.ResultScanned{Dir: "/share/page", Files: []wire.SharedFile{{Path: "index.html", Size: 4, SHA256: strings.Repeat("a", 64)}}}
	}
	return nopStream{}, nil
}

func filesRig(t *testing.T, proto int) (*keepRig, *filesLink) {
	t.Helper()
	k, l := execRig(t, proto)
	f := &filesLink{execLink: l}
	k.h.link = f
	return k, f
}

func TestAPublishsScanAndUploadGoToTheTasksRunner(t *testing.T) {
	k, l := filesRig(t, wire.ProtoResultFiles)
	ctx := context.Background()
	got, err := k.h.c.ResultScan(ctx, "t1", "/share/page")
	if err != nil || got.Dir != "/share/page" || len(got.Files) != 1 {
		t.Fatalf("ResultScan gave %+v, %v", got, err)
	}
	puts := []wire.ResultPut{{Path: "index.html", Size: 4, URL: "http://store.test/k"}}
	if err := k.h.c.ResultUpload(ctx, "t1", "/share/page", puts); err != nil {
		t.Fatal(err)
	}
	sent := l.bodies()
	scan, ok := sent[0].(wire.ResultScan)
	if len(sent) != 2 || !ok || scan.Task != "t1" || scan.Path != "/share/page" {
		t.Fatalf("sent %+v, want a scan of t1's /share/page, then an upload", sent)
	}
	if up, ok := sent[1].(wire.ResultUpload); !ok || up.Task != "t1" || up.Dir != "/share/page" || len(up.Puts) != 1 {
		t.Errorf("result.upload sent %+v", sent[1])
	}
}

func TestAPublishOnARunnerBeforeResultFilesIsRefusedNamingItsProtocol(t *testing.T) {
	k, l := filesRig(t, wire.ProtoTypedPrompt)
	ctx := context.Background()
	_, err := k.h.c.ResultScan(ctx, "t1", "/share/page")
	if !errors.Is(err, domain.ErrRefused) || !errors.Is(err, domain.ErrOldRunner) || !strings.Contains(err.Error(), "protocol 9") {
		t.Errorf("ResultScan on a protocol 9 runner gave %v, want a refusal naming protocol 9", err)
	}
	if err := k.h.c.ResultUpload(ctx, "t1", "/share/page", nil); !errors.Is(err, domain.ErrOldRunner) {
		t.Errorf("ResultUpload on a protocol 9 runner gave %v, want a refusal", err)
	}
	if sent := l.bodies(); len(sent) != 0 {
		t.Fatalf("sent %+v to a runner that cannot serve them", sent)
	}
}
