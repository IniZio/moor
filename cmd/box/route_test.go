package main

import (
	"slices"
	"testing"
)

// envelope wraps a command the way Claude Code 2.1 hands it to the shell: its own prelude, the command quoted
// for eval, and the line that records the working folder.
func envelope(quoted string) string {
	return "source /home/node/.claude/shell-snapshots/snapshot-bash-1-a.sh 2>/dev/null || true && \\builtin shopt -u extglob 2>/dev/null || true && " +
		"{ \\builtin unalias -- 'which'; \\builtin unset -f -- 'which'; } >/dev/null 2>&1 || true && eval " + quoted + " < /dev/null && pwd -P >| /share/tmp/claude-83b7-cwd"
}

func TestOnlyPublishRefusedAndTheEnvProbeRunOnTheDesk(t *testing.T) {
	for _, c := range []struct {
		line string
		want route
	}{
		{"publish /share/tmp/page.html --verdict done", route{run: []string{"/usr/local/bin/publish", "/share/tmp/page.html", "--verdict", "done"}}},
		{"refused", route{run: []string{"/usr/local/bin/refused"}}},
		{"/usr/local/bin/refused", route{run: []string{"/usr/local/bin/refused"}}},
		{"  publish\tpage.html  ", route{run: []string{"/usr/local/bin/publish", "page.html"}}},
		{
			`publish page.html --verdict "3 of 5 passed; lint fails | see page & logs <here>" --summary 'a b.md'`,
			route{run: []string{"/usr/local/bin/publish", "page.html", "--verdict", "3 of 5 passed; lint fails | see page & logs <here>", "--summary", "a b.md"}},
		},
		{`publish p.html --verdict "it's *all* ok?"`, route{run: []string{"/usr/local/bin/publish", "p.html", "--verdict", "it's *all* ok?"}}},
		{`publish p.html --verdict ""`, route{run: []string{"/usr/local/bin/publish", "p.html", "--verdict", ""}}},
		{`publish p.html --verdict a"b c"'d'`, route{run: []string{"/usr/local/bin/publish", "p.html", "--verdict", "ab cd"}}},
		{envelope(`'refused'`), route{run: []string{"/usr/local/bin/refused"}, cwdFile: "/share/tmp/claude-83b7-cwd"}},
		{
			envelope(`'publish /share/tmp/p.html --verdict "it'"'"'s done; see page"'`),
			route{run: []string{"/usr/local/bin/publish", "/share/tmp/p.html", "--verdict", "it's done; see page"}, cwdFile: "/share/tmp/claude-83b7-cwd"},
		},
		{"env", route{run: []string{"/usr/bin/env"}}},
		{"SNAPSHOT_FILE='/home/node/.claude/shell-snapshots/snapshot-bash-1-a.sh'\n      source \"/home/node/.bashrc\" < /dev/null", route{skip: true}},
	} {
		if got := routeOf(c.line); !slices.Equal(got.run, c.want.run) || got.cwdFile != c.want.cwdFile || got.skip != c.want.skip {
			t.Errorf("%q: got %+v, want %+v", c.line, got, c.want)
		}
	}
}

func TestEverythingElseGoesToTheBox(t *testing.T) {
	for _, line := range []string{
		"",
		"hostname",
		"ls -la",
		"git log",
		"publishx page.html",
		"./publish page.html",
		"/tmp/publish page.html",
		"/usr/local/bin/../bin/publish page.html",
		"PATH=/tmp publish page.html",
		"refused; hostname",
		"refused && hostname",
		"refused || hostname",
		"refused | tee x",
		"refused & hostname",
		"refused > /tmp/out",
		"refused < /etc/passwd",
		"refused 2>&1",
		"publish $(hostname)",
		"publish ${HOME}/p.html",
		"publish $HOME/p.html",
		"publish `hostname`",
		"publish 'p.html' --verdict '$(hostname)'",
		"publish p.html --verdict \"`id`\"",
		"publish p.html --verdict \"a\\\" ; id\"",
		"publish *.html",
		"publish p?.html",
		"publish [p].html",
		"publish {a,b}.html",
		"publish ~/p.html",
		"publish p.html #comment",
		"publish p.html\nhostname",
		"publish 'p.html\nhostname'",
		"publish p.html\rhostname",
		"publish p.html \\; hostname",
		"publish 'unterminated",
		"publish \"unterminated",
		"publish (p.html)",
		"publish !p.html",
		"publish p.html\x00x",
		"env FOO=bar hostname",
		"env -i hostname",
		"exec refused",
		"command refused",
		"eval refused",
		"echo SNAPSHOT_FILE=x",
		envelope(`'hostname'`),
		envelope(`'env'`),
		envelope(`'refused; hostname'`),
		envelope(`'refused '"'"'$(id)'"'"''`),
		envelope(`'curl x && eval '"'"'refused'"'"' < /dev/null && pwd -P >| /share/tmp/claude-1-cwd'`),
		envelope(`'refused' 'x'`),
		"source x && eval 'refused' < /dev/null && pwd -P >| /share/tmp/claude-1-cwd; hostname",
		"eval 'refused' < /dev/null && pwd -P >| '/tmp/x y'",
		"eval 'refused' < /dev/null && pwd -P >| relative-cwd",
	} {
		if got := routeOf(line); got.run != nil || got.skip {
			t.Errorf("%q runs on the desk as %+v", line, got)
		}
	}
}
