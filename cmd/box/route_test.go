package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

// envelope wraps a command the way Claude Code 2.1 hands it to the shell: its own prelude, the command quoted
// for eval, and the line that records the working folder.
func envelope(quoted string) string {
	return "source /home/node/.claude/shell-snapshots/snapshot-bash-1-a.sh 2>/dev/null || true && \\builtin shopt -u extglob 2>/dev/null || true && " +
		"{ \\builtin unalias -- 'which'; \\builtin unset -f -- 'which'; } >/dev/null 2>&1 || true && eval " + quoted + " < /dev/null && pwd -P >| /share/tmp/claude-83b7-cwd"
}

// evidence is a line an agent ran: the verdict's escaped dollar once sent it to the Box.
const evidence = `publish /tmp/page.html --verdict "ran ls; echo exit=\$? once: listed 13 entries, exit=0"`

func TestOnlyPublishRefusedAndTheEnvProbeRunOnTheDesk(t *testing.T) {
	pub := func(args ...string) route { return route{run: append([]string{"/usr/local/bin/publish"}, args...)} }
	for _, c := range []struct {
		line string
		want route
	}{
		{"publish /share/tmp/page.html --verdict done", pub("/share/tmp/page.html", "--verdict", "done")},
		{"refused", route{run: []string{"/usr/local/bin/refused"}}},
		{"/usr/local/bin/refused", route{run: []string{"/usr/local/bin/refused"}}},
		{"  publish\tpage.html  ", pub("page.html")},
		{
			`publish page.html --verdict "3 of 5 passed; lint fails | see page & logs <here>" --summary 'a b.md'`,
			pub("page.html", "--verdict", "3 of 5 passed; lint fails | see page & logs <here>", "--summary", "a b.md"),
		},
		{`publish p.html --verdict "it's *all* ok?"`, pub("p.html", "--verdict", "it's *all* ok?")},
		{`publish p.html --verdict ""`, pub("p.html", "--verdict", "")},
		{`publish p.html --verdict a"b c"'d'`, pub("p.html", "--verdict", "ab cd")},
		{evidence, pub("/tmp/page.html", "--verdict", "ran ls; echo exit=$? once: listed 13 entries, exit=0")},
		{"publish p.html --verdict \"cost \\$5, said \\\"ok\\\", a\\\\b, \\`id\\`\"", pub("p.html", "--verdict", "cost $5, said \"ok\", a\\b, `id`")},
		{`publish p.html --verdict "a\nb \x \'"`, pub("p.html", "--verdict", `a\nb \x \'`)},
		{"publish 'p.html' --verdict '$(hostname) $HOME `id` \\'", pub("p.html", "--verdict", "$(hostname) $HOME `id` \\")},
		{`publish p.html --verdict "a\" ; id"`, pub("p.html", "--verdict", `a" ; id`)},
		{"publish p.html --verdict 'two\nlines'", pub("p.html", "--verdict", "two\nlines")},
		{"publish p.html #comment", pub("p.html")},
		{"publish p.html \\\n--verdict \"a\\\nb\" 'c\\\nd'", pub("p.html", "--verdict", "ab", "c\\\nd")},
		{"publish !p.html", pub("!p.html")},
		{"\"publish\" p.html", pub("p.html")},
		{envelope(`'refused'`), route{run: []string{"/usr/local/bin/refused"}, cwdFile: "/share/tmp/claude-83b7-cwd"}},
		{
			envelope(`'publish /share/tmp/p.html --verdict "it'"'"'s done; see page"'`),
			route{run: []string{"/usr/local/bin/publish", "/share/tmp/p.html", "--verdict", "it's done; see page"}, cwdFile: "/share/tmp/claude-83b7-cwd"},
		},
		{
			envelope("'" + strings.ReplaceAll(evidence, "'", `'"'"'`) + "'"),
			route{run: pub("/tmp/page.html", "--verdict", "ran ls; echo exit=$? once: listed 13 entries, exit=0").run, cwdFile: "/share/tmp/claude-83b7-cwd"},
		},
		{"env", route{run: []string{"/usr/bin/env"}}},
		{`propose "Add a fact" /tmp/prop`, route{run: []string{"/usr/local/bin/propose", "Add a fact", "/tmp/prop"}}},
		{`ask "Which one?" a b`, route{run: []string{"/usr/local/bin/ask", "Which one?", "a", "b"}}},
		{"SNAPSHOT_FILE='/home/node/.claude/shell-snapshots/snapshot-bash-1-a.sh'\n      source \"/home/node/.bashrc\" < /dev/null", route{skip: true}},
	} {
		if got := routeOf(c.line); !slices.Equal(got.run, c.want.run) || got.cwdFile != c.want.cwdFile || got.skip != c.want.skip {
			t.Errorf("%q: got %q, want %q", c.line, got.run, c.want.run)
		}
	}
}

// refusals are desk-tool lines that are not one plain command, each with what the refusal names.
var refusals = []struct{ line, tool, found string }{
	{"PATH=/tmp publish page.html", "publish", "a variable assignment"},
	{"refused; hostname", "refused", "several commands"},
	{"refused && hostname", "refused", "several commands"},
	{"refused || hostname", "refused", "several commands"},
	{"hostname; refused", "refused", "several commands"},
	{"refused | tee x", "refused", "a pipe"},
	{"refused & hostname", "refused", "several commands"},
	{"refused &", "refused", "a background &"},
	{"! refused", "refused", "a shell keyword"},
	{"refused > /tmp/out", "refused", "a redirection"},
	{"refused < /etc/passwd", "refused", "a redirection"},
	{"refused 2>&1", "refused", "a redirection"},
	{"publish p.html --verdict ok <<EOF\nx\nEOF", "publish", "a here-document"},
	{"cat > /tmp/p.html <<'EOF'\n<p>hi</p>\nEOF\npublish /tmp/p.html --verdict ok", "publish", "several commands"},
	{"cat > /tmp/p.html <<EOF && publish /tmp/p.html --verdict ok\n<p>hi</p>\nEOF", "publish", "several commands"},
	{"(publish p.html --verdict ok)", "publish", "several commands"},
	{"if true; then publish p.html; fi", "publish", "several commands"},
	{"ls $(publish p.html)", "publish", "a command substitution"},
	{"publish $(hostname)", "publish", "a command substitution"},
	{"publish p.html --verdict \"$(hostname)\"", "publish", "a command substitution"},
	{"publish ${HOME}/p.html", "publish", "a variable"},
	{"publish $HOME/p.html", "publish", "a variable"},
	{"publish p.html --verdict \"exit=$?\"", "publish", "a variable"},
	{"publish `hostname`", "publish", "a backtick command substitution"},
	{"publish p.html --verdict \"`id`\"", "publish", "a backtick command substitution"},
	{"publish p.html --verdict $((1+1))", "publish", "an arithmetic expansion"},
	{"publish <(cat p.html)", "publish", "a process substitution"},
	{"publish p.html --verdict $'a\\tb'", "publish", "an ANSI-C quote"},
	{"publish p.html --verdict $\"a\"", "publish", "a $\"…\" quote"},
	{"publish *.html", "publish", "a glob"},
	{"publish p?.html", "publish", "a glob"},
	{"publish [p].html", "publish", "a glob"},
	{"publish {a,b}.html", "publish", "a brace expansion"},
	{"publish ~/p.html", "publish", "a tilde"},
	{"publish p.html \\; hostname", "publish", "a backslash outside quotes"},
	{"publish p.html\nhostname", "publish", "several commands"},
	{"publish p.html\rhostname", "publish", "a carriage return or NUL byte"},
	{"publish p.html\x00x", "publish", "a carriage return or NUL byte"},
	{"publish 'unterminated", "publish", "text the shell cannot parse"},
	{"publish \"unterminated", "publish", "text the shell cannot parse"},
	{"publish (p.html)", "publish", "text the shell cannot parse"},
	{"box list; hostname", "box", "several commands"},
	{"box exec web -- ls $HOME", "box", "a variable"},
	{envelope(`'refused; hostname'`), "refused", "several commands"},
	{envelope(`'refused "$(id)"'`), "refused", "a command substitution"},
}

func TestADeskToolLineThatIsNotPlainIsRefusedOnTheDesk(t *testing.T) {
	for _, c := range refusals {
		want := "moor: " + c.tool + " must run as a single plain command with literal arguments, but this line has " + c.found + "."
		if got := routeOf(c.line); !slices.Equal(got.run, []string{"/usr/local/bin/box", "deny", want}) {
			t.Errorf("%q: got %q, want the refusal naming %s", c.line, got.run, c.found)
		}
	}
	got := routeOf(`publish $(x); echo "exit=$?"`)
	if len(got.run) != 3 || got.run[1] != "deny" || got.echo != "exit=\x01" {
		t.Errorf("a refusal with an exit echo runs as %+v", got)
	}
}

func TestBoxDenyPrintsTheSentenceAndExits2(t *testing.T) {
	var out, errw bytes.Buffer
	if code := run([]string{"deny", "moor: no."}, func(string) string { return "" }, &out, &errw, live); code != 2 || errw.String() != "moor: no.\n" || out.Len() != 0 {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out.String(), errw.String())
	}
}

func TestEverythingElseGoesToTheBox(t *testing.T) {
	for _, line := range []string{
		"",
		"hostname",
		"ls -la",
		"git log",
		"echo publish",
		"publishx page.html",
		"./publish page.html",
		"/tmp/publish page.html",
		"/usr/local/bin/../bin/publish page.html",
		"$P page.html",
		"env FOO=bar hostname",
		"env -i hostname",
		"exec refused",
		"command refused",
		"eval refused",
		"echo SNAPSHOT_FILE=x",
		"echo 'unterminated publish",
		envelope(`'hostname'`),
		envelope(`'env'`),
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
