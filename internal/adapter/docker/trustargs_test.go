package docker

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAPartPointsEachToolAtTheProxysCertificates(t *testing.T) {
	d, err := New(Config{Prefix: "moorft-trust"})
	if err != nil {
		t.Fatal(err)
	}
	args := d.trustArgs(layout{}, "boxca")
	for _, want := range []string{
		"SSL_CERT_FILE=/ca/bundle.pem", "CURL_CA_BUNDLE=/ca/bundle.pem", "GIT_SSL_CAINFO=/ca/bundle.pem", "REQUESTS_CA_BUNDLE=/ca/bundle.pem",
		"PIP_CERT=/ca/bundle.pem", "AWS_CA_BUNDLE=/ca/bundle.pem", "NODE_EXTRA_CA_CERTS=/ca/ca.crt", "DENO_TLS_CA_STORE=system",
	} {
		name, _, _ := strings.Cut(want, "=")
		if !slices.Contains(args, want) {
			t.Errorf("a part has no %s: %q", want, args)
		}
		if _, err := domain.ParseEnvName(name); err == nil {
			t.Errorf("the settings may set %s, which the Box sets itself", name)
		}
	}
}

// trustedPlaces shows each place a command runs has every certificate variable, and each place in the Box itself every
// proxy variable and the Java build tools' settings too. An ssh session is the agent's session: one forced command serves both.
func trustedPlaces(t *testing.T, d *Docker, task domain.TaskID) {
	box := d.name(task, string(Box))
	resetSetup(t, box)
	defer resetSetup(t, box)
	defer sh(t, "docker", "exec", "-u", DefaultBoxUID, box, "sh", "-c", "rm -f /workspace/*.place")
	if _, err := d.Setup(context.Background(), task, domain.MainBox, "env >/workspace/setup.place"); err != nil {
		t.Fatal(err)
	}
	n, err := d.StartExec(context.Background(), task, domain.MainBox, "", "env >/workspace/exec.place")
	if err != nil || execEnd(t, d, task, n).Code != 0 {
		t.Fatalf("exec %d: %v", n, err)
	}
	trust := domain.EnvNames(domain.BoxTrust)
	inBoxToo := slices.Concat(trust, domain.EnvNames(domain.BoxProxyEnv("")), []string{"GRADLE_OPTS", "MAVEN_OPTS", "MAVEN_ARGS"})
	for _, p := range []struct {
		name, script string
		want         []string
	}{
		{"the agent's session", "printenv", inBoxToo},
		{"the setup line", "cat /workspace/setup.place", inBoxToo},
		{"a Box exec", "cat /workspace/exec.place", inBoxToo},
		{"docker run", "docker run -q --rm --entrypoint env " + nestedImage, trust},
		{"docker exec", "docker run -q -d --name places --entrypoint sleep " + nestedImage + " 300 >/dev/null && docker exec places env; docker rm -f places >/dev/null", trust},
		{"a build step", "printf 'FROM " + nestedImage + "\nRUN env >/tmp/env\n' | docker build -q -t places - >/dev/null && docker run -q --rm --entrypoint cat places /tmp/env; docker rmi places >/dev/null", trust},
	} {
		out, err := inBox(d, task, p.script)
		got := envMap(out)
		missing := slices.DeleteFunc(slices.Clone(p.want), func(name string) bool { return got[name] != "" })
		if err != nil || len(missing) > 0 {
			t.Errorf("%s has no %q: %v: %s", p.name, missing, err, out)
		}
	}
}
