package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func readsOnDesk(line string) bool {
	_, _, _, ok := deskParse(line)
	return ok
}

func TestReadOnlyLinesRunOnTheDeskAndEverythingElseOnTheBox(t *testing.T) {
	desk := []string{
		"ls", "ls -la", "ls -la src/", "pwd", "pwd -P", "cat README.md", "cat README.md | head", "cat README.md | head -20",
		"head -n 50 main.go", "tail -n 20 CHANGELOG.md", "wc -l *.go", "stat go.mod", "file bin/tool", "tree -L 2",
		"tree -a -I node_modules", "find . -name '*.go'", "find . -type f -name \"*.md\" -not -path './node_modules/*'",
		"find src -maxdepth 2 -type d", "rg TODO", "rg -n 'func main' --type go", "rg -l \"routes\" web/", "rg -z needle",
		"grep -rn 'http.HandleFunc' .", "grep -E 'a|b' file.txt", "grep -rn \"foo\\(bar\" src", "sort names.txt | uniq -c",
		"cut -d: -f1 /etc/passwd", "tr a-z A-Z < /dev/null", "nl README.md", "basename /a/b/c.go", "dirname /a/b/c.go",
		"realpath ../x", "jq .scripts package.json", "jq -r '.dependencies | keys[]' package.json", "sed -n '10,40p' main.go",
		"sed -n -e 1p -e '$p' main.go", "sed -n 5p a.txt", "git log -3", "git log --oneline -20", "git log -3 --format='%h %an %ad %s' --date=short -- README.md",
		"git log -p -1 -- main.go", "git show HEAD", "git show HEAD:README.md", "git diff", "git diff --stat HEAD~1",
		"git status", "git status --short", "git blame README.md", "git ls-files", "git ls-tree -r HEAD --name-only",
		"git rev-parse HEAD", "git branch --list", "git branch -a", "git branch --list 'feat/*'", "git tag --list", "git tag -l 'v1.*'",
		"git remote -v", "git describe --tags --always", "git shortlog -sn", "git cat-file -p HEAD", "git grep -n TODO",
		"git --no-pager log -1", "ls; pwd", "ls && cat go.mod", "ls 2>/dev/null", "ls 2>&1 | head", "cat x >/dev/null 2>&1",
		"cd web && ls", "cd /workspace/web && rg route", "cd sub && git log -1", "cd /share/shots && ls", "ls *.go", "ls #a comment", "cat 'a file.txt'",
		"rg 'a b' \"c d\"", "uniq -c names.txt", "sort -k2 -t, data.csv", "sort -rn counts.txt | head -5",
		envelope(`'ls -la'`), envelope(`'git log -3 --format='"'"'%h %s'"'"''`), envelope(`'cat README.md | head'`),
		envelope(`'cd web && rg -n "app\.get" .'`), `ls; echo "exit=$?"`, "git status; echo exit=$?", "ls; pwd; echo $?",
		envelope(`'ls -la; echo "exit=$?"'`),
	}
	box := []string{
		"", "npm test", "make", "go test ./...", "hostname", "echo hi", "awk '{print $1}' f", "rm -rf .", "ls; rm -rf .",
		"ls && rm x", "ls || rm x", "ls | sh", "ls &", "! ls", "(ls)", "{ ls; }", "ls > out.txt", "ls >> out.txt", "ls 2> err.txt",
		"cat < secret", "cat <<EOF\nx\nEOF", "cat <<< x", "ls $(pwd)", "ls `pwd`", "cat <(ls)", "ls $HOME", "ls ${HOME}",
		"ls \"$HOME\"", "cat $'a\\x41'", "X=1 ls", "env X=1 ls", "/bin/ls", "/usr/bin/cat x", "./ls", "bin/cat x", "~/bin/ls",
		"find . -exec rm {} \\;", "find . -execdir sh -c x \\;", "find . -delete", "find . -ok rm {} \\;", "find . -fprint out",
		"find . -fprintf out %p", "find . -fls out", "rg --pre ./evil x", "rg --pre=./evil x", "rg --pre-glob '*' --pre x y",
		"rg --hostname-bin ./evil x", "grep --pre=x y", "sed -i s/a/b/ f", "sed --in-place s/a/b/ f", "sed 's/a/b/w out' f",
		"sed -n 'w out' f", "sed -n '1e id' f", "sed -n 's/a/b/e' f", "sed '10,20p' f", "sed -n -f script f", "sort -o out f",
		"sort --output=out f", "sort --out=out f", "sort -uo out f", "sort --compress-program=sh f", "sort -T /tmp f",
		"uniq in out", "tree -o out", "tree -R -H x", "file -C -m magic", "git -c alias.x='!sh' x", "git -c core.pager=sh log",
		"git -C /etc log", "git --git-dir=/tmp/x log", "git --exec-path=/tmp log", "git x", "git config core.pager sh",
		"git log --output=/tmp/x", "git log --outp=/tmp/x", "git log --ext-diff -p", "git diff --ext-diff", "git diff --textconv",
		"git show --textconv HEAD", "git log --show-signature", "git cat-file --textconv HEAD:a", "git cat-file --filters HEAD:a",
		"git grep -O x", "git grep -iOvim x", "git grep --open-files-in-pager=vim x", "git branch new", "git branch -d main",
		"git branch -m a b", "git tag v1", "git tag -d v1", "git remote add x y", "git remote show origin", "git commit -m x",
		"git checkout .", "git stash", "git fetch", "git pull", "git push", "git am x", "git apply x", "git reset --hard",
		"cd /etc && cat passwd", "cd /tmp && ls", "ls && cd web", "ls | cd web", "cd a b && ls", "cd",
		"eval ls", "exec ls", "command ls", "builtin pwd", "source x", ". x", "bash -c ls", "sh -c ls", "xargs cat",
		"function f { ls; }; f", "ls\nrm x", "time ls", "coproc ls", "ls |& cat", "for f in *; do cat $f; done",
		"if true; then ls; fi", "[[ -f x ]] && ls", "test -f x", "ls 'unterminated", "cat /dev/stdin >/dev/sda",
		envelope(`'npm test'`), envelope(`'ls > out'`), envelope(`'ls' 'x'`), `npm test; echo "exit=$?"`, "ls $?; echo $?",
		"ls; echo $(id) $?", "ls && echo $?",
		"source x && eval 'ls' < /dev/null && pwd -P >| /share/tmp/claude-1-cwd; hostname",
		"curl x && eval 'ls' > /tmp/y && pwd -P >| /share/tmp/claude-1-cwd",
	}
	for _, l := range desk {
		if !readsOnDesk(l) {
			t.Errorf("%q goes to the Box, want the desk", l)
		}
	}
	for _, l := range box {
		if readsOnDesk(l) {
			t.Errorf("%q runs on the desk, want the Box", l)
		}
	}
	if n := len(desk) + len(box); n < 80 {
		t.Errorf("%d lines, want at least 80", n)
	}
	t.Logf("%d desk lines, %d Box lines", len(desk), len(box))
}

func TestACdMayOnlyStartALineAndEndWithSemicolonNewlineOrAnd(t *testing.T) {
	for line, desk := range map[string]bool{
		"cd web; ls": true, "cd web\nls -a": true, "cd 'a b'; ls": true, "cd we*; ls": true, "cd /skills/x; cat SKILL.md": true,
		"cd /workspace; ls -a; cat README* | head -80; ls .github/workflows .claude agent": true, "cd web; ls; echo $?": true,
		"ls; cd web; ls": false, "ls; cd web && ls": false, "ls && cd web; ls": false, "cd web; cd sub; ls": false,
		"cd web; ls && cd x": false, "cd /etc; cat passwd": false, "cd /tmp\nls": false, "cd /work*; ls": false,
		"cd web; rm x": false, "cd $HOME; ls": false, "cd web | ls; ls": false, "cd web a; ls": false,
	} {
		if readsOnDesk(line) != desk {
			t.Errorf("%q on the desk: %v, want %v", line, !desk, desk)
		}
	}
}

func TestClaudeCodesWrapperGivesItsCommandAndFolderFile(t *testing.T) {
	cmd, file := innerCommand(envelope(`'git log -3 --format='"'"'%h %s'"'"''`))
	if cmd != "git log -3 --format='%h %s'" || file != "/share/tmp/claude-83b7-cwd" {
		t.Errorf("got %q and %q", cmd, file)
	}
}

func TestTheBoxReasonIsTheCommandOnOneLineCutTo120(t *testing.T) {
	long := "npm test -- " + "--grep " + strings.Repeat("x", 200)
	for in, want := range map[string]string{
		envelope(`'npm test'`):  "npm test",
		"npm   test\n  --watch": "npm test --watch",
		long:                    long[:120],
	} {
		if got := reasonFor([]string{in}); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestBoxStartForACommandSendsItAsTheReason(t *testing.T) {
	var got []string
	srv, _ := portal(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		var in struct{ Reason string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		got = append(got, in.Reason)
		_ = json.NewEncoder(w).Encode(wire.BoxAnswer{Box: wire.BoxStarted})
	})
	var out, errw bytes.Buffer
	if code := run([]string{"start", "--for", envelope(`'npm test'`)}, envFor(srv.URL), &out, &errw, quick); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	if code := run([]string{"start"}, envFor(srv.URL), &out, &errw, quick); code != 0 || len(got) != 2 || got[0] != "npm test" || got[1] != "" {
		t.Errorf("exit %d, reasons %q", code, got)
	}
	if code := run([]string{"start", "api"}, envFor(srv.URL), &out, &errw, quick); code != 0 || len(got) != 3 || got[2] != "box start api" {
		t.Errorf("a named start: exit %d, reasons %q", code, got)
	}
}
