package wire_test

import (
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func TestResultFilesFollowsTheTypedPrompt(t *testing.T) {
	if wire.ProtoResultFiles != wire.ProtoTypedPrompt+1 || wire.Proto < wire.ProtoResultFiles {
		t.Fatalf("ProtoResultFiles %d, Proto %d: a runner that serves result.scan and result.upload speaks ProtoResultFiles", wire.ProtoResultFiles, wire.Proto)
	}
	if wire.KindResultScan != "result.scan" || wire.KindResultUpload != "result.upload" {
		t.Fatalf("kinds %q and %q are renamed", wire.KindResultScan, wire.KindResultUpload)
	}
}
