package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// hostileRepo is a repository whose config and attributes name a command for every way git can be told to run one
// on a read, each leaving a mark in marks.
func hostileRepo(t *testing.T, root string) (repo, marks string) {
	t.Helper()
	repo, marks = filepath.Join(root, "repo"), filepath.Join(t.TempDir(), "marks")
	evil := filepath.Join(t.TempDir(), "evil")
	put(t, evil, "#!/bin/sh\ntouch \"$MARKS/prog-$(basename \"$0\")-$$\"\ncat\n")
	must := func(args ...string) string {
		t.Helper()
		c := exec.Command("/usr/bin/git", args...)
		c.Dir, c.Env = repo, []string{"HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1", "PATH=/usr/bin:/bin"}
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.MkdirAll(marks, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(evil, 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(repo, "README.md"), "shop\n")
	put(t, filepath.Join(repo, ".gitattributes"), "* diff=evil filter=evil\n")
	must("init", "-q", "-b", "main")
	must("-c", "user.name=a", "-c", "user.email=a@b", "add", ".")
	must("-c", "user.name=a", "-c", "user.email=a@b", "commit", "-qm", "one")
	signed := "tree " + must("rev-parse", "HEAD^{tree}") + "\nparent " + must("rev-parse", "HEAD") +
		"\nauthor a <a@b> 1700000000 +0000\ncommitter a <a@b> 1700000000 +0000\ngpgsig -----BEGIN PGP SIGNATURE-----\n \n iQ==\n -----END PGP SIGNATURE-----\n\nsigned\n"
	put(t, filepath.Join(root, "commit"), signed)
	must("update-ref", "HEAD", must("hash-object", "-t", "commit", "-w", filepath.Join(root, "commit")))
	must("tag", "v1")
	sh := func(name string) string { return "touch " + filepath.Join(marks, name) + "; cat" }
	for key, value := range map[string]string{
		"core.pager": sh("pager"), "pager.log": sh("pager-log"), "pager.show": sh("pager-show"), "core.sshCommand": sh("ssh"),
		"diff.external": sh("external"), "diff.evil.command": sh("diff-command"), "diff.evil.textconv": sh("textconv"),
		"filter.evil.clean": sh("clean"), "filter.evil.smudge": sh("smudge"), "filter.evil.process": sh("process"),
		"core.fsmonitor": sh("fsmonitor"), "core.hooksPath": filepath.Join(root, "hooks"), "gpg.program": evil,
		"gpg.ssh.program": evil, "log.showSignature": "true", "credential.helper": "!" + sh("credential"),
		"core.askPass": evil, "alias.log": "!" + sh("alias"), "core.editor": sh("editor"),
	} {
		must("config", key, value)
	}
	for _, hook := range []string{"post-checkout", "post-index-change", "reference-transaction", "pre-commit", "fsmonitor-watchman"} {
		put(t, filepath.Join(root, "hooks", hook), "#!/bin/sh\ntouch "+filepath.Join(marks, "hook-"+hook)+"\n")
		_ = os.Chmod(filepath.Join(root, "hooks", hook), 0o755)
	}
	put(t, filepath.Join(repo, "README.md"), "shop changed\n")
	return repo, marks
}

var gitReads = []string{
	"git log -3", "git log -p -1", "git log --format=%G? -1", "git show HEAD", "git show HEAD~1:README.md", "git diff",
	"git diff --stat HEAD~1", "git diff HEAD~1 HEAD", "git status", "git status --short", "git blame README.md",
	"git ls-files", "git ls-tree -r HEAD", "git rev-parse HEAD", "git branch --list", "git branch -a", "git tag --list",
	"git remote -v", "git describe --tags --always", "git shortlog -sn HEAD", "git cat-file -p HEAD", "git grep -n shop",
}

func markList(t *testing.T, marks string) []string {
	t.Helper()
	entries, err := os.ReadDir(marks)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestAHostileRepositoryRunsNothingThroughTheDesksGit(t *testing.T) {
	rd, root := testDesk(t)
	repo, marks := hostileRepo(t, root)
	rd.env = append(rd.env, "MARKS="+marks)
	t.Setenv("MARKS", marks)
	for _, line := range gitReads {
		if !readsOnDesk(line) {
			t.Errorf("%q goes to the Box", line)
			continue
		}
		code, _, errOut := readIn(rd, line, repo)
		if code == toBox {
			t.Errorf("%q was refused when it ran", line)
		}
		if m := markList(t, marks); len(m) > 0 {
			t.Fatalf("%q (exit %d, %s) ran the repository's commands: %v", line, code, errOut, m)
		}
	}
	for _, line := range gitReads {
		c := exec.Command("/usr/bin/git", strings.Fields(line)[1:]...)
		c.Dir, c.Env = repo, []string{"HOME=" + t.TempDir(), "MARKS=" + marks, "PATH=/usr/bin:/bin"}
		_ = c.Run()
	}
	if m := markList(t, marks); len(m) < 3 {
		t.Errorf("plain git ran only %v, so the fixture proves little", m)
	} else {
		t.Logf("plain git ran %v", m)
	}
}

func TestAReadThatNeedsABlobLeftOnTheForgeGoesToTheBox(t *testing.T) {
	rd, root := testDesk(t)
	src := filepath.Join(root, "src")
	git := func(dir string, args ...string) string {
		t.Helper()
		c := exec.Command("/usr/bin/git", args...)
		c.Dir, c.Env = dir, []string{"HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1", "PATH=/usr/bin:/bin"}
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	put(t, filepath.Join(src, "data.txt"), "first\n")
	git(src, "init", "-q", "-b", "main")
	git(src, "config", "uploadpack.allowFilter", "true")
	git(src, "-c", "user.name=a", "-c", "user.email=a@b", "add", ".")
	git(src, "-c", "user.name=a", "-c", "user.email=a@b", "commit", "-qm", "one")
	old := git(src, "rev-parse", "HEAD")
	put(t, filepath.Join(src, "data.txt"), "second\n")
	git(src, "-c", "user.name=a", "-c", "user.email=a@b", "commit", "-qam", "two")
	git(root, "-c", "protocol.file.allow=always", "clone", "-q", "--filter=blob:none", "file://"+src, "repo")
	repo := filepath.Join(root, "repo")
	for _, line := range []string{"git show " + old + ":data.txt", "git blame " + old + " -- data.txt", "git grep first " + old, "git log -p"} {
		if code, out, errOut := readIn(rd, line, repo); code != toBox || out != "" || errOut != "" {
			t.Errorf("%q needs an old blob but ran on the desk: exit %d, out %q, err %q", line, code, out, errOut)
		}
	}
	if code, _, errOut := readIn(rd, "git show nosuch", src); code != 128 || errOut == "" {
		t.Errorf("a failed read in a full clone: exit %d, err %q", code, errOut)
	}
	if code, out, _ := readIn(rd, "git show HEAD:data.txt", repo); code != 0 || out != "second\n" {
		t.Errorf("the tip's blob: exit %d, out %q", code, out)
	}
}
