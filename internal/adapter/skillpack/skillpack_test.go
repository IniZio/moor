package skillpack_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/IniZio/moor/internal/adapter/skillpack"
)

func file(path, text string) skillpack.File {
	return skillpack.File{Path: path, Size: int64(len(text)), Read: func() ([]byte, error) { return []byte(text), nil }}
}

func build(files ...skillpack.File) skillpack.Pack {
	b := skillpack.NewBuilder()
	for _, f := range files {
		b.Add(f)
	}
	return b.Pack()
}

type member struct {
	body string
	mode int64
}

func members(t *testing.T, archive []byte) map[string]member {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]member{}
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(tr)
		out[h.Name] = member{string(body), h.Mode}
	}
}

func TestEachFolderWithASkillFileIsInTheArchiveWithItsBytesAndItsExecutableBit(t *testing.T) {
	script := file("skills/audit/run.sh", "echo ok\n")
	script.Exec = true
	p := build(file("skills/audit/SKILL.md", "audit"), script, file("skills/notes/SKILL.md", "notes"), file("skills/skills.lock", "pins"), file("tasks/a.yaml", "x"))
	if p.Problem != "" || strings.Join(p.Names, ",") != "audit,notes" {
		t.Fatalf("names %v, problem %q", p.Names, p.Problem)
	}
	got := members(t, p.Archive)
	want := map[string]member{"audit/SKILL.md": {"audit", 0o644}, "audit/run.sh": {"echo ok\n", 0o755}, "notes/SKILL.md": {"notes", 0o644}}
	if len(got) != len(want) {
		t.Fatalf("archive holds %v", got)
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s = %+v, want %+v", name, got[name], w)
		}
	}
}

func TestTheSameSkillsMakeTheSameBytesInAnyOrder(t *testing.T) {
	a := build(file("skills/a/SKILL.md", "1"), file("skills/b/SKILL.md", "2"), file("skills/a/x.md", "3"))
	b := build(file("skills/a/x.md", "3"), file("skills/b/SKILL.md", "2"), file("skills/a/SKILL.md", "1"))
	if !bytes.Equal(a.Archive, b.Archive) {
		t.Error("two orders of the same files made two archives")
	}
}

func TestNoSkillsMakeNoArchive(t *testing.T) {
	for name, p := range map[string]skillpack.Pack{
		"nothing": build(), "only a lock file": build(file("skills/skills.lock", "x")), "only tasks": build(file("tasks/a.yaml", "x")),
	} {
		if p.Archive != nil || len(p.Names) != 0 || p.Problem != "" {
			t.Errorf("%s made %+v", name, p)
		}
	}
}

func TestAFolderThatIsNoSkillIsLeftOutAndNamedWhileTheOthersStay(t *testing.T) {
	p := build(file("skills/good/SKILL.md", "x"), file("skills/readme-only/README.md", "x"), file("skills/Bad_Name/SKILL.md", "x"))
	if strings.Join(p.Names, ",") != "good" {
		t.Fatalf("names %v", p.Names)
	}
	for _, want := range []string{"skills/readme-only has no SKILL.md", "skills/Bad_Name is not named in lower case letters, digits and hyphens"} {
		if !strings.Contains(p.Problem, want) {
			t.Errorf("problem %q lacks %q", p.Problem, want)
		}
	}
}

func TestAnythingOverALimitRefusesAllSkillsAndSaysWhich(t *testing.T) {
	tooMany := []skillpack.File{file("skills/a/SKILL.md", "x")}
	for i := 0; i <= skillpack.MaxFiles; i++ {
		tooMany = append(tooMany, file("skills/a/f"+strings.Repeat("x", i%7)+string(rune('a'+i%26))+string(rune('a'+i/26%26))+string(rune('a'+i/676))+".md", "x"))
	}
	link := file("skills/a/link", "SKILL.md")
	link.Symlink = true
	huge := skillpack.File{Path: "skills/a/huge.md", Size: skillpack.MaxFileBytes + 1, Read: func() ([]byte, error) { panic("an oversize file was read") }}
	big := func(name string) skillpack.File {
		return skillpack.File{Path: name, Size: skillpack.MaxFileBytes, Read: func() ([]byte, error) { return bytes.Repeat([]byte("x"), skillpack.MaxFileBytes), nil }}
	}
	tests := map[string]struct {
		files []skillpack.File
		want  string
	}{
		"a file over its cap":   {[]skillpack.File{file("skills/a/SKILL.md", "x"), huge}, "skills/a/huge.md is 513 KiB, over the cap of 512 KiB for one file"},
		"a binary file":         {[]skillpack.File{file("skills/a/SKILL.md", "x"), file("skills/a/x.png", "PNG\x00\x01")}, "skills/a/x.png is a binary file"},
		"a link":                {[]skillpack.File{file("skills/a/SKILL.md", "x"), link}, "skills/a/link is a link"},
		"too many files":        {tooMany, "over the cap of 500 files"},
		"too many bytes in all": {[]skillpack.File{big("skills/a/1"), big("skills/a/2"), big("skills/a/3"), big("skills/a/4"), big("skills/a/5"), big("skills/a/6"), big("skills/a/7"), big("skills/a/8"), big("skills/a/9"), file("skills/a/SKILL.md", "x")}, "over the cap of 4 MiB in all"},
	}
	for name, tc := range tests {
		p := build(tc.files...)
		if p.Archive != nil || len(p.Names) != 0 || !strings.HasPrefix(p.Problem, "The skills are not placed: ") || !strings.Contains(p.Problem, tc.want) {
			t.Errorf("%s: %+v, want a refusal that says %q", name, p, tc.want)
		}
	}
}

func TestAFolderHomeIsReadLikeAFetchedOne(t *testing.T) {
	home := fstest.MapFS{
		"skills/audit/SKILL.md": {Data: []byte("audit"), Mode: 0o644}, "skills/audit/run.sh": {Data: []byte("x"), Mode: 0o755},
		"skills/audit/link": {Data: []byte("audit"), Mode: fs.ModeSymlink},
		"tasks/a.yaml":      {Data: []byte("x")},
	}
	if p := skillpack.ReadFS(home); !strings.Contains(p.Problem, "skills/audit/link is a link") {
		t.Errorf("a link in the folder: %+v", p)
	}
	delete(home, "skills/audit/link")
	p := skillpack.ReadFS(home)
	got := members(t, p.Archive)
	if p.Problem != "" || got["audit/run.sh"].mode != 0o755 || got["audit/SKILL.md"].body != "audit" {
		t.Errorf("pack %+v, members %v", p, got)
	}
	if p := skillpack.ReadFS(fstest.MapFS{"tasks/a.yaml": {Data: []byte("x")}}); p.Archive != nil || p.Problem != "" {
		t.Errorf("a folder with no skills/ made %+v", p)
	}
}
