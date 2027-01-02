package main

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/hostcheck"
)

// checkHost is a host made of files: a folder of devices, a meminfo, and commands first on PATH.
func checkHost(t *testing.T, devices []string, commands map[string]string) hostProbe {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(filepath.Join(root, "dev", "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(bin, 0o755)
	for _, d := range devices {
		if err := os.WriteFile(filepath.Join(root, "dev", d), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range commands {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	meminfo := filepath.Join(root, "meminfo")
	_ = os.WriteFile(meminfo, []byte("MemAvailable: 100 kB\nSwapFree:       8388608 kB\n"), 0o600)
	return hostProbe{dev: filepath.Join(root, "dev"), meminfo: meminfo, processors: 4}
}

var everything = map[string]string{"docker": "exit 0", "systemctl": "exit 0", "loginctl": "echo yes"}

func lacking(name string) map[string]string {
	m := map[string]string{}
	for k, v := range everything {
		if k != name {
			m[k] = v
		}
	}
	return m
}

func checkLines(t *testing.T, p hostProbe) ([]string, error) {
	t.Helper()
	var out bytes.Buffer
	err := check(context.Background(), nil, &out, p)
	return strings.Split(strings.TrimSpace(out.String()), "\n"), err
}

func TestCheckSaysYesToEachNeedOfAHostThatHasThemAll(t *testing.T) {
	lines, err := checkLines(t, checkHost(t, []string{"kvm", "net/tun"}, everything))
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if len(lines) != 8 {
		t.Fatalf("%d lines, want one per need: %q", len(lines), lines)
	}
	for _, l := range lines {
		if !strings.HasPrefix(l, "yes  ") {
			t.Errorf("line %q, want yes", l)
		}
	}
	t.Logf("moor-runner check:\n%s", strings.Join(lines, "\n"))
}

func TestCheckWithoutKVMSaysWhatToDoAndFails(t *testing.T) {
	lines, err := checkLines(t, checkHost(t, []string{"net/tun"}, everything))
	if err == nil || !strings.Contains(err.Error(), "/dev/kvm") {
		t.Fatalf("err = %v, want a refusal naming /dev/kvm", err)
	}
	if !strings.HasPrefix(lines[1], "no   /dev/kvm") || !strings.Contains(lines[1], "nested virtualisation") {
		t.Errorf("kvm line %q", lines[1])
	}
	t.Logf("moor-runner check:\n%s\n%v", strings.Join(lines, "\n"), err)
}

func TestCheckWithoutDockerFails(t *testing.T) {
	lines, err := checkLines(t, checkHost(t, []string{"kvm", "net/tun"}, lacking("docker")))
	if err == nil || !strings.Contains(err.Error(), "Docker") {
		t.Fatalf("err = %v, want a refusal naming Docker", err)
	}
	if !strings.HasPrefix(lines[0], "no   Docker does not answer") {
		t.Errorf("docker line %q", lines[0])
	}
}

func TestCheckShowsLackOfLingerAndManagerButPasses(t *testing.T) {
	cmds := lacking("systemctl")
	cmds["loginctl"] = "echo no"
	lines, err := checkLines(t, checkHost(t, []string{"kvm", "net/tun"}, cmds))
	if err != nil {
		t.Fatalf("check: %v, want a pass: these only hold tasks back", err)
	}
	if !strings.HasPrefix(lines[5], "no   no systemd user manager") || !strings.HasPrefix(lines[6], "no   linger is off") {
		t.Errorf("lines %q", lines[5:])
	}
}

func sliceHostProbe(t *testing.T, quota string) hostProbe {
	cmds := lacking("docker")
	cmds["docker"] = "echo '24|[name=seccomp]|systemd'"
	cmds["systemctl"] = "echo " + quota
	return checkHost(t, []string{"kvm", "net/tun"}, cmds)
}

func TestCheckSaysHowManyProcessorsTheBoxesShareWhenTheSliceHasAQuota(t *testing.T) {
	lines, err := checkLines(t, sliceHostProbe(t, "8s"))
	if err != nil {
		t.Fatal(err)
	}
	if last := lines[len(lines)-1]; last != "yes  Boxes share at most 1 of 4 processors" {
		t.Errorf("last line %q", last)
	}
}

func TestCheckWarnsWhenTheBoxSliceHasNoQuotaAndStillPasses(t *testing.T) {
	lines, err := checkLines(t, sliceHostProbe(t, "infinity"))
	if err != nil {
		t.Fatalf("check: %v, want a pass: the cap only warns", err)
	}
	want := "no   Boxes have no shared processor cap, so they can take the whole host. Run sudo systemctl set-property moor-boxes.slice CPUQuota=100%"
	if last := lines[len(lines)-1]; last != want {
		t.Errorf("last line %q, want %q", last, want)
	}
}

func TestCheckJSONIsTheFacts(t *testing.T) {
	var out bytes.Buffer
	if err := check(context.Background(), []string{"-json"}, &out, checkHost(t, []string{"kvm"}, everything)); err != nil {
		t.Fatalf("check -json: %v, want the facts and no refusal, which the reader decides", err)
	}
	if !strings.Contains(out.String(), `"kvm":true`) || !strings.Contains(out.String(), `"tun":false`) || !strings.Contains(out.String(), `"processors":4`) {
		t.Errorf("facts %s", out.String())
	}
}

func TestJoinRefusesAHostThatCannotRunATask(t *testing.T) {
	s := newStandIns()
	url := joinPortal(t, http.StatusOK, &s.joins)
	env := s.env()
	env.facts = func(context.Context) hostcheck.Facts {
		return hostcheck.Facts{Docker: "not found", KVM: true, Tun: true}
	}
	err := join(context.Background(), joinArgs(url, filepath.Join(t.TempDir(), "k")), env)
	if err == nil || !strings.Contains(err.Error(), "Docker") {
		t.Fatalf("err = %v, want a refusal naming Docker", err)
	}
	if len(s.joins) != 0 || len(s.svc.units) != 0 {
		t.Errorf("%d joins and %d units, want none", len(s.joins), len(s.svc.units))
	}
	if !strings.Contains(s.out.String(), "no   Docker does not answer") {
		t.Errorf("output %q, want the check printed", s.out.String())
	}
}

func TestTheHelloOfAKubeRunnerSaysWhatTaskPodsCanDo(t *testing.T) {
	// docker answers here and the runner pod has /dev/kvm, but neither is what a task pod has.
	p := checkHost(t, []string{"kvm", "net/tun"}, lacking("docker"))
	p.provider = "kube"
	f := helloFacts(p, "m-1")(context.Background())
	if f.Provider != domain.ProviderKube || f.SleepKeeps || f.Warm {
		t.Errorf("provider %q sleep_keeps %v warm %v, want kube false false", f.Provider, f.SleepKeeps, f.Warm)
	}
	if f.KVM || f.KVMOpen || !f.Tun || f.Docker != "" {
		t.Errorf("kvm %v/%v tun %v docker %q, want no kvm, tun, no docker error", f.KVM, f.KVMOpen, f.Tun, f.Docker)
	}
	if stop := f.Stopping(); len(stop) != 0 {
		t.Errorf("a kube host stops for %v, want nothing", stop)
	}
}

func TestTheHelloOfADockerRunnerKeepsItsFacts(t *testing.T) {
	f := helloFacts(checkHost(t, []string{"kvm", "net/tun"}, everything), "m-1")(context.Background())
	if f.Provider != "" || !f.SleepKeeps || !f.Warm || !f.KVM || !f.Tun {
		t.Errorf("facts %+v, want a Docker host with sleep, warm, kvm and tun", f)
	}
}

func TestTheHelloOfARunnerWhoseOwnServiceRunsAloneSaysNoOtherRunner(t *testing.T) {
	cmds := lacking("systemctl")
	cmds["systemctl"] = `case "$*" in *list-units*) echo "moor-runner-m-1.service loaded active running moor runner m-1" ;; esac`
	f := helloFacts(checkHost(t, []string{"kvm", "net/tun"}, cmds), "m-1")(context.Background())
	if len(f.Runners) != 0 {
		t.Errorf("runners %q, want none: the runner's own service is no other runner", f.Runners)
	}
	if last := f.Lines()[len(f.Lines())-1]; !last.OK || last.Text != "no other moor runner runs here" {
		t.Errorf("line %+v, want yes", last)
	}
}

func TestTheHelloOfARunnerBesideASecondOneNamesOnlyTheSecond(t *testing.T) {
	cmds := lacking("systemctl")
	cmds["systemctl"] = `case "$*" in *list-units*) printf '%s\n' "moor-runner-m-1.service loaded active running moor runner m-1" "moor-runner-m-2.service loaded active running moor runner m-2" ;; esac`
	f := helloFacts(checkHost(t, []string{"kvm", "net/tun"}, cmds), "m-1")(context.Background())
	last := f.Lines()[len(f.Lines())-1]
	if last.OK || !strings.HasPrefix(last.Text, "moor-runner-m-2.service already runs") {
		t.Errorf("line %+v, want a lack naming only moor-runner-m-2.service", last)
	}
}
