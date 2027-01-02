package wire_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/wire"
)

var fence = wire.Fence{Task: "t1", Run: 2, Gen: 3}

var repo = wire.Repo{Host: "forge.example", Path: "acme/app"}

var noneFree = 0.0

var warm = wire.WarmState{Key: "k1", Image: "moor-warm:3f9a2c", Volume: "moor-warm-3f9a2c", BuiltAt: time.Date(2026, 11, 27, 9, 30, 0, 0, time.UTC), Commit: "8d1e04"}

var messages = []struct {
	name   string
	msg    any
	fields string
}{
	{"error", &wire.Error{Code: wire.CodeBusy, Msg: "too many ops"}, "code msg"},
	{"hello", &wire.Hello{Runner: "r1", Proto: wire.Proto, Build: "b1", OS: "linux", Arch: "arm64", Content: "c1"}, "arch build content os proto runner"},
	{"challenge", &wire.Challenge{Nonce: []byte{1, 2}}, "nonce"},
	{"proof", &wire.Proof{Sig: []byte{3}}, "sig"},
	{"welcome", &wire.Welcome{Proto: wire.Proto, Gen: 4}, "gen proto"},
	{"update_required", &wire.UpdateRequired{ServerProto: 2, MinProto: 2}, "min_proto server_proto"},
	{"refused", &wire.Refused{Reason: "unknown runner"}, "reason"},
	{"relink", &wire.Relink{}, ""},
	{"runner.status", &wire.RunnerStatus{}, ""},
	{"runner.status reply", &wire.RunnerStatusReply{Build: "b1", Proto: 1, Slots: 4, Tasks: 1}, "build proto slots tasks"},
	{"runner.report", &wire.RunnerReport{}, ""},
	{"runner.report reply", &wire.RunnerReportReply{MemAvailable: 20}, "mem_available"},
	{"runner.report reply with processors", &wire.RunnerReportReply{MemAvailable: 20, CPUFree: &noneFree}, "cpu_free mem_available"},
	{"task.start", &wire.TaskStart{
		Fence: fence, Repo: repo, Commit: "abc", Setup: "make setup", Prompt: "show it", ReviewPrompt: "check it", Skills: []string{"drive"},
		Spec:    &wire.Spec{Name: "pr-evidence", File: "specs/pr-evidence.yaml"},
		Event:   &wire.Event{Source: "forge", Group: "acme/app#7", Rev: "abc", Context: json.RawMessage(`{"n":7}`)},
		Harness: "claude",
		Warm:    &warm, BudgetSeconds: 3600, ModelToken: "tok", Proxies: wire.ProxyAccess{Portal: "https://portal.example.com", BoxToken: "box.a", DeskToken: "desk.b"},
		SecretRules: json.RawMessage(`[{"host":"example.com"}]`),
		Images:      &wire.Images{Box: "registry.example.org/box:2", Desk: "registry.example.org/desk:2", Relay: "registry.example.org/relay:2", Proxy: "registry.example.org/proxy:2"},
	}, "budget commit event gen harness images model_token prompt proxies repo review_prompt run secret_rules setup skills spec task warm"},
	{"images", &wire.Images{Box: "registry.example.org/box:2", Desk: "registry.example.org/desk:2", Relay: "registry.example.org/relay:2", Proxy: "registry.example.org/proxy:2"}, "box desk proxy relay"},
	{"task.watch", &wire.TaskWatch{}, ""},
	{"task.watch line", &wire.TaskWatchLine{Fence: fence, Part: "box", State: "up", Code: 0}, "code gen part run state task"},
	{"task.watch exec line", &wire.TaskWatchLine{Fence: fence, Part: wire.ExecPart, State: wire.ExecEnded, Code: 2, Exec: &wire.WatchExec{Box: "web", N: 3}}, "code exec gen part run state task"},
	{"box.recreate", &wire.BoxRecreate{Fence: fence, HomeCommit: "h1", Warm: &warm}, "gen home_commit run task warm"},
	{"task.stop", &wire.TaskStop{Fence: fence}, "gen run task"},
	{"box.stop", &wire.BoxStop{Fence: fence}, "gen run task"},
	{"box.start", &wire.BoxStart{Fence: fence}, "gen run task"},
	{"box.start reply", &wire.BoxStartReply{Started: true}, "started"},
	{"task.release", &wire.TaskRelease{Task: "t1"}, "task"},
	{"task.list", &wire.TaskList{}, ""},
	{"task.list reply", &wire.TaskListReply{Tasks: []wire.ListedTask{{Fence: fence, Containers: []string{"desk"}}}}, "tasks"},
	{"term.attach", &wire.TermAttach{Task: "t1", Mode: "steer", Cols: 80, Rows: 24, History: 1000}, "cols history mode rows task"},
	{"update", &wire.Update{Build: "1.0.0-nightly.9", URL: "https://releases.example.org/v1.0.0-nightly.9/moor-runner-1.0.0-nightly.9-linux-arm64.tar.gz", SHA256: "ab12", Signature: []byte{7}}, "build sha256 signature url"},
	{"warm.build", &wire.WarmBuild{
		Key: "k1", Task: "w1", Repo: repo, Commit: "abc", Setup: "make setup", Patches: []wire.Patch{{Name: "01-fix.patch", Diff: "diff"}},
		Proxies: wire.ProxyAccess{Portal: "https://portal.example.com", BoxToken: "box.a"}, Images: &wire.Images{Box: "registry.example.org/box:2"}, BudgetSeconds: 900,
	}, "budget commit images key patches proxies repo setup task"},
	{"warm.build reply", &wire.WarmBuildReply{State: warm}, "state"},
	{"warm state", &warm, "built_at commit image key volume"},
	{"warm.remove", &wire.WarmRemove{Keys: []string{"k1"}}, "keys"},
	{"warm.remove reply", &wire.WarmRemoveReply{
		Gone: []wire.WarmGone{{Key: "k1", Image: "moor-warm:3f9a2c", Volume: "moor-warm-3f9a2c", ImageBytes: 5, VolumeBytes: 6}}, Busy: []string{"k2"}, Leftovers: []string{"volume v"},
	}, "busy gone leftovers"},
	{"gitcache.list", &wire.GitCacheList{}, ""},
	{"gitcache.list reply", &wire.GitCacheListReply{Mirrors: []wire.GitMirror{{
		Repo: repo, Branch: "main", Tip: "8d1e04f", SizeBytes: 84_000_000, Packs: 3, FilledAt: warm.BuiltAt, RefreshedAt: warm.BuiltAt.Add(time.Hour),
		FirstFillSeconds: 802, Failure: "the mirror has no complete fill", Busy: true,
	}}}, "mirrors"},
	{"git mirror", &wire.GitMirror{
		Repo: repo, Branch: "main", Tip: "8d1e04f", SizeBytes: 1, Packs: 1, FilledAt: warm.BuiltAt, RefreshedAt: warm.BuiltAt, FirstFillSeconds: 1, Failure: "f", Busy: true,
	}, "branch busy failure filled_at first_fill_seconds packs refreshed_at repo size_bytes tip"},
	{"warm.save", &wire.WarmSave{Fence: wire.Fence{Task: "t1", Run: 1, Gen: 2}, Key: "k1", Dir: "web"}, "dir gen key run task"},
	{"warm.save reply", &wire.WarmSaveReply{State: wire.WarmState{Key: "k1", Image: "img"}}, "state"},
	{"warm.check", &wire.WarmCheck{Fence: wire.Fence{Task: "t1", Run: 1, Gen: 2}, Key: "k1", Spec: wire.BoxSpec{Repo: repo, Setup: "make setup", Dir: "web"}}, "gen key run spec task"},
	{"warm.check reply", &wire.WarmCheckReply{Output: "ok", SetupFailed: "no"}, "output setup_failed"},
	{"gitcache.remove", &wire.GitCacheRemove{Repos: []wire.Repo{repo}}, "repos"},
	{"gitcache.remove reply", &wire.GitCacheRemoveReply{Gone: []wire.Repo{repo}, Busy: []wire.Repo{{Host: "forge.example", Path: "acme/web"}}}, "busy gone"},
}

func TestMessagesRoundTrip(t *testing.T) {
	for _, m := range messages {
		data, err := json.Marshal(m.msg)
		if err != nil {
			t.Fatalf("%s: %v", m.name, err)
		}
		back := reflect.New(reflect.TypeOf(m.msg).Elem()).Interface()
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(back); err != nil {
			t.Fatalf("%s: %v", m.name, err)
		}
		if !reflect.DeepEqual(back, m.msg) {
			t.Errorf("%s: %+v came back as %+v", m.name, m.msg, back)
		}
		if got := fieldNames(t, data); got != m.fields {
			t.Errorf("%s: fields %q, want %q", m.name, got, m.fields)
		}
	}
}

func TestErrorMatchesOnCodeAlone(t *testing.T) {
	err := fmt.Errorf("call: %w", &wire.Error{Code: wire.CodeRefused, Msg: "superseded"})
	if !errors.Is(err, &wire.Error{Code: wire.CodeRefused}) {
		t.Error("an error of the same code must match")
	}
	if errors.Is(err, &wire.Error{Code: wire.CodeBusy}) {
		t.Error("an error of another code must not match")
	}
}

func TestAnOldRunnersReportReadsAsFreeProcessorsNotKnownAndNoneFreeStaysZero(t *testing.T) {
	var old wire.RunnerReportReply
	if err := json.Unmarshal([]byte(`{"mem_available":20}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.CPUFree != nil {
		t.Fatalf("a reply with no cpu_free reads as %v free, want not known", *old.CPUFree)
	}
	var none wire.RunnerReportReply
	if err := json.Unmarshal([]byte(`{"mem_available":20,"cpu_free":0}`), &none); err != nil {
		t.Fatal(err)
	}
	if none.CPUFree == nil || *none.CPUFree != 0 {
		t.Fatalf("a reply of cpu_free 0 reads as %v, want known and zero", none.CPUFree)
	}
}

func TestTaskStartOmitsTheOptionalFieldsOnAPlainPrompt(t *testing.T) {
	data, err := json.Marshal(wire.TaskStart{Fence: fence, Prompt: "fix it"})
	if err != nil {
		t.Fatal(err)
	}
	for _, optional := range []string{"spec", "event", "review_prompt", "images"} {
		if got := fieldNames(t, data); strings.Contains(got, optional) {
			t.Errorf("fields %q", got)
		}
	}
}

func fieldNames(t *testing.T, data []byte) string {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	slices.Sort(names)
	return strings.Join(names, " ")
}

func TestAnOlderPortalsTaskStartStillReadsWithNoWarmState(t *testing.T) {
	var s wire.TaskStart
	dec := json.NewDecoder(strings.NewReader(`{"task":"t1","run":1,"gen":1,"prompt":"fix it","warm_state":""}`))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil || s.Warm != nil {
		t.Fatalf("%+v, %v: an older portal's empty warm state reads as no warm state", s.Warm, err)
	}
}

func TestAnOlderRunnersHelloStillReads(t *testing.T) {
	var h wire.Hello
	if err := json.Unmarshal([]byte(`{"runner":"r1","proto":2,"build":"b1"}`), &h); err != nil || h.OS != "" || h.Arch != "" || h.Content != "" {
		t.Fatalf("%+v, %v: a hello without a platform or content reads as one that tells neither", h, err)
	}
}

func TestTheSumLineIsWhatSha256sumWritesForTheAsset(t *testing.T) {
	name := wire.RunnerAsset("1.0.0-nightly.9", "linux", "amd64")
	if name != "moor-runner-1.0.0-nightly.9-linux-amd64.tar.gz" {
		t.Fatalf("asset %q", name)
	}
	if got := string(wire.SumLine("ab12", name)); got != "ab12  moor-runner-1.0.0-nightly.9-linux-amd64.tar.gz\n" {
		t.Fatalf("sum line %q", got)
	}
}
