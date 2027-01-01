package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

const imageArgs = "-box-image registry.example.org/box:1 -desk-image registry.example.org/desk:1 -relay-image registry.example.org/relay:1 -proxy-image registry.example.org/proxy:1"

func TestTheJoinCommandCarriesTheOperatorsRunnerArgsOnTheSameLine(t *testing.T) {
	t.Parallel()
	a := newApp(t, withPublicURL, func(c *config) { c.runnerArgs = imageArgs + " -clone-url http://src.example.org/{path}.git" })
	r := a.do(req{method: http.MethodPost, path: "/api/hosts", person: "Mia"})
	r.has(t, http.StatusCreated)
	var out struct {
		JoinCommand string `json:"join_command"`
	}
	if err := json.Unmarshal([]byte(r.body), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.JoinCommand, "moor-runner join -portal https://portal.example.com -id m-") || !strings.HasSuffix(out.JoinCommand, " -key runner.key -clone-url http://src.example.org/{path}.git") || strings.Contains(out.JoinCommand, "-box-image") || strings.Contains(out.JoinCommand, "\n") {
		t.Fatalf("join command = %q", out.JoinCommand)
	}
}

func TestTheTaskImagesAreReadFromTheRunnerArgs(t *testing.T) {
	t.Parallel()
	want := wire.Images{Box: "registry.example.org/box:1", Desk: "registry.example.org/desk:1", Relay: "registry.example.org/relay:1", Proxy: "registry.example.org/proxy:1"}
	if got := runnerImages(imageArgs + " -clone-url http://src.example.org/{path}.git"); got != want {
		t.Fatalf("images %+v, want %+v", got, want)
	}
	if got := runnerImages("--box-image=b:2 -harness claude -desk-image"); got != (wire.Images{Box: "b:2"}) {
		t.Fatalf("the = form and a flag with no value: %+v", got)
	}
	if got := runnerImages(""); got != (wire.Images{}) {
		t.Fatalf("no args: %+v", got)
	}
}

func TestJoinArgsDropTheImageFlagsAndKeepTheRest(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ in, want string }{
		{"", ""},
		{imageArgs, ""},
		{imageArgs + " -clone-url http://src.example.org/{path}.git", "-clone-url http://src.example.org/{path}.git"},
		{"--box-image=b:2 -desk-image=d:2 -harness claude", "-harness claude"},
		{"-harness claude -proxy-image", "-harness claude"},
		{"-clone-url x --relay-image r:1", "-clone-url x"},
	} {
		if got := joinArgs(c.in); got != c.want {
			t.Errorf("joinArgs(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRunnerArgsComeFromAFlagOrItsVariableAndStayOnOneLine(t *testing.T) {
	t.Parallel()
	e := goodEnv()
	e["PORTAL_RUNNER_ARGS"] = "-box-image a"
	if c, err := parseConfig(nil, env(e)); err != nil || c.runnerArgs != "-box-image a" {
		t.Fatalf("from the variable: %q, %v", c.runnerArgs, err)
	}
	if c, err := parseConfig([]string{"-runner-args", "-box-image b"}, env(e)); err != nil || c.runnerArgs != "-box-image b" {
		t.Fatalf("from the flag: %q, %v", c.runnerArgs, err)
	}
	if _, err := parseConfig([]string{"-runner-args", "-box-image b\nrm -rf /"}, env(goodEnv())); err == nil {
		t.Error("runner args with a line break were accepted")
	}
	if c, err := parseConfig(nil, env(goodEnv())); err != nil || c.runnerArgs != "" {
		t.Errorf("by default: %q, %v", c.runnerArgs, err)
	}
}
