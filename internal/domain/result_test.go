package domain

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
)

func TestAManifestAtItsCapsFitsHalfALinkFrameAndOneFileMoreIsRefused(t *testing.T) {
	m := ResultManifest{Entry: "0"}
	for i := range MaxResultFiles {
		path := strconv.Itoa(i) + strings.Repeat("<", MaxResultPathBytes-len(strconv.Itoa(i)))
		if i == 0 {
			path = "0"
		}
		m.Files = append(m.Files, ResultFile{Path: path, Size: 1 << 40, ContentType: "image/" + strings.Repeat("x", MaxResultTypeBytes-6)})
	}
	if err := m.Check(); err != nil {
		t.Fatal(err)
	}
	if body, _ := json.Marshal(m); len(body) > 1<<19 {
		t.Fatalf("a manifest at its caps is %d bytes, over half a 1 MiB link frame", len(body))
	}
	more := m
	more.Files = append(m.Files[:MaxResultFiles:MaxResultFiles], ResultFile{Path: "one more", ContentType: "text/plain"})
	long := ResultManifest{Entry: "x", Files: []ResultFile{{Path: "x", ContentType: "text/plain"}, {Path: strings.Repeat("a", MaxResultPathBytes+1), ContentType: "text/plain"}}}
	kind := ResultManifest{Entry: "x", Files: []ResultFile{{Path: "x", ContentType: "text/" + strings.Repeat("a", MaxResultTypeBytes)}}}
	for name, c := range map[string]struct {
		m    ResultManifest
		want string
	}{
		"one file more": {more, "257 files, over the cap of 256"},
		"a long path":   {long, "257 bytes, over the cap of 256"},
		"a long type":   {kind, "over the cap of 128"},
	} {
		if err := c.m.Check(); !errors.Is(err, ErrBadManifest) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
