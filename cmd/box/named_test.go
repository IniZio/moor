package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func TestEachMovedVerbNamesItsToolAndSendsNothing(t *testing.T) {
	srv, c := portal(t, reply(wire.BoxAnswer{Box: wire.BoxRunning}))
	for line, tool := range map[string]string{
		"start": "box_start", "start web": "box_start", "start web --fresh": "box_start", "exec web -- ls": "box_exec",
		"port web 3000": "box_port", "stop web": "box_stop", "list": "box_list",
	} {
		args := strings.Fields(line)
		var out, errw bytes.Buffer
		code := run(args, envFor(srv.URL), &out, &errw, quick)
		if want := "box: box " + args[0] + " moved: use the " + tool + " tool\n"; code != 2 || out.Len() != 0 || errw.String() != want {
			t.Errorf("box %s: exit %d, stdout %q, stderr %q, want exit 2 and %q", line, code, out.String(), errw.String(), want)
		}
	}
	if c.count() != 0 {
		t.Errorf("%d calls were sent", c.count())
	}
}

func TestTheBoxToolRunsOnTheDeskWhateverTheLineAsksOfTheBox(t *testing.T) {
	for _, line := range []string{
		"box start api", "box start api --fresh", "box stop api", "box list", "box port api 3000",
		"box exec web -- curl -sf http://api:3000/",
		"box exec api -- sh -c 'mkdir -p /tmp/api && echo hi > /tmp/api/index.html'",
		"/usr/local/bin/box list",
		envelope(`'box exec web -- ls'`),
	} {
		got := routeOf(line)
		if len(got.run) == 0 || got.run[0] != "/usr/local/bin/box" {
			t.Errorf("%q runs as %+v, want the box tool on the desk", line, got)
		}
	}
	for _, line := range []string{"boxes list", "./box list", "echo box list"} {
		if got := routeOf(line); got.run != nil {
			t.Errorf("%q runs as %+v", line, got)
		}
	}
}
