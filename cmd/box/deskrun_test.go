package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "confine" {
		os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr, live))
	}
	os.Exit(m.Run())
}

// testDesk is a desk rooted at a temporary folder whose git is the image's wrapper, run by this host's bash.
func testDesk(t *testing.T) (reading, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("../../images/desk/git-wrapper")
	if err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(t.TempDir(), "git")
	text := strings.Replace(string(src), "#!/usr/bin/bash.real", "#!/bin/bash", 1)
	if err := os.WriteFile(wrapper, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	plain := lookupIn("/usr/bin", "/bin")
	self, _ := os.Executable()
	rd := reading{
		roots: []string{root}, env: readerEnv(t.TempDir()), limit: 20 * time.Second, maxOut: 1 << 20, self: self,
		lookup: func(name string) (string, error) {
			if name == "git" {
				return wrapper, nil
			}
			return plain(name)
		},
	}
	return rd, root
}

func readIn(rd reading, line, dir string) (int, string, string) {
	var out, errw bytes.Buffer
	code := rd.read(line, dir, &out, &errw)
	return code, out.String(), errw.String()
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAReadRunsOnTheDeskAndRecordsItsFolder(t *testing.T) {
	rd, root := testDesk(t)
	put(t, filepath.Join(root, "web/README.md"), "one\ntwo\nthree\n")
	cwd := filepath.Join(t.TempDir(), "cwd")
	code, out, errOut := readIn(rd, strings.Replace(envelope("'cd web && cat README.md | head -2'"), "/share/tmp/claude-83b7-cwd", cwd, 1), root)
	if code != 0 || out != "one\ntwo\n" {
		t.Fatalf("exit %d, out %q, err %q", code, out, errOut)
	}
	if got, _ := os.ReadFile(cwd); string(got) != filepath.Join(root, "web")+"\n" {
		t.Errorf("the folder file holds %q", got)
	}
	if code, _, _ := readIn(rd, "cat missing.txt", root); code != 1 {
		t.Errorf("a failing reader exited %d, want its own 1", code)
	}
}

func TestWhatOnlyGlobbingOrTheFolderRevealsSendsTheLineToTheBoxWithNoOutput(t *testing.T) {
	rd, root := testDesk(t)
	put(t, filepath.Join(root, "--pre=./evil"), "")
	put(t, filepath.Join(root, "a.txt"), "needle\n")
	for _, line := range []string{"ls && grep needle *", "cd .. && ls", "cd a.txt/../.. && ls"} {
		if code, out, errOut := readIn(rd, line, root); code != toBox || out != "" || errOut != "" {
			t.Errorf("%q: exit %d, out %q, err %q", line, code, out, errOut)
		}
	}
	if code, _, _ := readIn(rd, "ls", "/etc"); code != toBox {
		t.Errorf("a read from outside the roots exited %d", code)
	}
}

func TestACdFirstMovesTheRestOfTheLineAndAFailedOneGoesToTheBox(t *testing.T) {
	rd, root := testDesk(t)
	put(t, filepath.Join(root, "web/README.md"), "one\n")
	put(t, filepath.Join(root, "wx/b"), "")
	put(t, filepath.Join(root, "a.txt"), "")
	for _, line := range []string{"cd web; cat README.md", "cd web\ncat README.md", "cd we*; cat README.md"} {
		if code, out, errOut := readIn(rd, line, root); code != 0 || out != "one\n" {
			t.Errorf("%q: exit %d, out %q, err %q", line, code, out, errOut)
		}
	}
	for _, line := range []string{"cd a.txt; ls", "cd missing; ls", "cd w*; ls", "cd ..; ls"} {
		if code, out, errOut := readIn(rd, line, root); code != toBox || out != "" || errOut != "" {
			t.Errorf("%q: exit %d, out %q, err %q", line, code, out, errOut)
		}
	}
}

func TestOnlyAFullPathCdIntoTheRootsReadsFromOutsideThem(t *testing.T) {
	rd, root := testDesk(t)
	put(t, filepath.Join(root, "web/README.md"), "one\n")
	saved := deskRoots
	deskRoots = []string{root}
	t.Cleanup(func() { deskRoots = saved })
	cwd := filepath.Join(t.TempDir(), "cwd")
	line := strings.Replace(envelope("'cd "+root+"/web; cat README.md'"), "/share/tmp/claude-83b7-cwd", cwd, 1)
	if code, out, errOut := readIn(rd, line, "/etc"); code != 0 || out != "one\n" {
		t.Errorf("a full-path cd from outside the roots: exit %d, out %q, err %q", code, out, errOut)
	}
	if got, _ := os.ReadFile(cwd); string(got) != filepath.Join(root, "web")+"\n" {
		t.Errorf("the folder file holds %q", got)
	}
	for _, line := range []string{"cd web; ls", "cd /etc; ls", "cd " + root + "/missing; ls"} {
		if code, _, _ := readIn(rd, line, "/etc"); code != toBox {
			t.Errorf("%q from outside the roots exited %d", line, code)
		}
	}
}

func TestAReadGetsNoTaskSecretAndIsCutAndStopped(t *testing.T) {
	rd, root := testDesk(t)
	t.Setenv("MOOR_TASK_TOKEN", "task.secret")
	if _, out, _ := readIn(rd, "cat /proc/self/environ", root); strings.Contains(out, "MOOR") || !strings.Contains(out, "GIT_PAGER=cat") {
		t.Errorf("the reader's environment: %q", out)
	}
	put(t, filepath.Join(root, "big"), strings.Repeat("x", 5000))
	rd.maxOut = 100
	if _, out, errOut := readIn(rd, "cat big", root); len(out) != 100 || !strings.Contains(errOut, "cut at 100 bytes") {
		t.Errorf("a long output: %d bytes, err %q", len(out), errOut)
	}
	rd.limit = time.Second
	began := time.Now()
	if code, _, errOut := readIn(rd, "tail -f /dev/null | cat", root); code != 124 || time.Since(began) > 5*time.Second {
		t.Errorf("a reader past its time: exit %d after %s, err %q", code, time.Since(began), errOut)
	}
}

func TestAConfinedReaderWritesNoFile(t *testing.T) {
	rd, root := testDesk(t)
	target := filepath.Join(root, "made")
	out, err := exec.Command(rd.self, "confine", "/usr/bin/touch", "touch", target).CombinedOutput()
	if err == nil {
		t.Errorf("touch under confinement succeeded: %s", out)
	}
	if _, err := os.Stat(target); err == nil {
		t.Error("touch under confinement made the file")
	}
	rd.confine = true
	put(t, filepath.Join(root, "a.txt"), "x\n")
	if code, got, errOut := readIn(rd, "ls 2>/dev/null | head -5", root); code != 0 || got != "a.txt\nmade\n" && got != "a.txt\n" {
		t.Errorf("confined readers: exit %d, out %q, err %q", code, got, errOut)
	}
}
