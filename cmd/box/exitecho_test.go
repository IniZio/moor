package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAnExitEchoAfterADeskProgramRunsOnTheDesk(t *testing.T) {
	for _, c := range []struct {
		line string
		want route
	}{
		{`box start api; echo "exit=$?"`, route{run: []string{"/usr/local/bin/box", "start", "api"}, echo: "exit=\x01"}},
		{"box list; echo exit=$?", route{run: []string{"/usr/local/bin/box", "list"}, echo: "exit=\x01"}},
		{"box list ;echo $? # a comment", route{run: []string{"/usr/local/bin/box", "list"}, echo: "\x01"}},
		{`box list; echo 'rc $?' "($?)" $?;`, route{run: []string{"/usr/local/bin/box", "list"}, echo: "rc $? (\x01) \x01"}},
		{
			envelope(`'box start api; echo "exit=$?"'`),
			route{run: []string{"/usr/local/bin/box", "start", "api"}, echo: "exit=\x01", cwdFile: "/share/tmp/claude-83b7-cwd"},
		},
	} {
		if got := routeOf(c.line); !slices.Equal(got.run, c.want.run) || got.echo != c.want.echo || got.cwdFile != c.want.cwdFile {
			t.Errorf("%q: got %+v, want %+v", c.line, got, c.want)
		}
	}
}

var nearMisses = []string{
	"box start $?; echo $?", "box start api; echo $HOME $?", "box start api; echo \"$HOME\" $?", "box start api; echo $(id) $?",
	"box start api; echo \"$(id)\" $?", "box start api; echo `id` $?", "box start api; echo \"`id`\" $?",
	"box start api; echo ${?}", "box start api; echo $$", "box start api; echo $!", "box start api; echo $#",
	"box start api; echo $1 $?", "box start api; echo \"$@\" $?", "box start api; echo $((1+1)) $?",
	"box start api; echo $?; hostname", "box start api; echo $?; echo $?", "box start api; hostname; echo $?",
	"box start api; echo done", "box start api; echo '$?'", "box start api && echo $?", "box start api || echo $?",
	"box start api | echo $?", "box start api & echo $?", "box start api\necho $?", "box start api; echo $? &",
	"box start api; echo $? > /tmp/x", "box start api; echo $? >&2", "box start api; echo -e \"$?\"", "box start api; echo -n $?",
	"box start api; echo \"a\\\"b $?\"", "box start api; echo a\\ b $?", "box start api; echo $'x' $?", "box start api; echo $\"x\" $?",
	"box start api; echo $?* ", "box start api; echo ~ $?", "box start api; echo {a,b} $?",
	"box start api; X=1 echo $?", "box start api; command echo $?", "box start api; /bin/echo $?", "box start api; printf $?",
	"box start api; echo $?\nhostname", "hostname; echo $?", "box start api; ! echo $?", "box start api; (echo $?)",
	"box start api; echo \"$?\x01\"", "box start api; echo \"$?\x1b[2J\"",
	envelope(`'box start api; echo "$(id)"'`), envelope(`'hostname; echo "exit=$?"'`),
}

func TestNearMissesOfAnExitEchoNeverRunTheirCommand(t *testing.T) {
	for _, line := range nearMisses {
		got := routeOf(line)
		denied := len(got.run) == 3 && got.run[1] == "deny"
		if denied != strings.Contains(line, "box start") || got.run != nil && !denied || got.skip {
			t.Errorf("%q runs as %+v, want a refusal on the desk for a box line and the Box for the rest", line, got)
		}
		if readsOnDesk(strings.Replace(line, "box start api", "ls", 1)) {
			t.Errorf("%q reads on the desk", line)
		}
	}
}

func TestBoxExitEchoPrintsTheTextWithTheExitCode(t *testing.T) {
	var out, errw bytes.Buffer
	if code := run([]string{"exit-echo", "2", `box start api; echo "exit=$?" '$?'`}, os.Getenv, &out, &errw, live); code != 0 || out.String() != "exit=2 $?\n" {
		t.Errorf("exit %d, printed %q %q", code, out.String(), errw.String())
	}
	out.Reset()
	if code := run([]string{"exit-echo", "2", "box start api; echo $(id)"}, os.Getenv, &out, &errw, live); code != 2 || out.Len() != 0 {
		t.Errorf("a line with no exit echo exited %d and printed %q", code, out.String())
	}
}

func TestADeskReadWithAnExitEchoPrintsItsCodeAndExitsAsTheShellWould(t *testing.T) {
	rd, root := testDesk(t)
	put(t, filepath.Join(root, "a.txt"), "one\n")
	cwd := filepath.Join(t.TempDir(), "cwd")
	for _, c := range []struct{ line, out string }{
		{`cat a.txt; echo "exit=$?"`, "one\nexit=0\n"},
		{"cat missing.txt; echo exit=$?", "exit=1\n"},
		{"ls; pwd; echo $? done", "a.txt\n" + root + "\n0 done\n"},
		{strings.Replace(envelope(`'cat missing.txt; echo "exit=$?"'`), "/share/tmp/claude-83b7-cwd", cwd, 1), "exit=1\n"},
	} {
		if code, out, errOut := readIn(rd, c.line, root); code != 0 || out != c.out {
			t.Errorf("%q exited %d with %q, want 0 with %q: %s", c.line, code, out, c.out, errOut)
		}
	}
	if got, err := os.ReadFile(cwd); err != nil || strings.TrimSpace(string(got)) != root {
		t.Errorf("the folder file holds %q, %v", got, err)
	}
	if code, out, _ := readIn(rd, "cat a.txt $?; echo $?", root); code != toBox || out != "" {
		t.Errorf("a read with $? in it exited %d with %q, want the Box", code, out)
	}
}
