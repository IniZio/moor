package web

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func (b *fakeBoxes) BoxExec(_ context.Context, id domain.TaskID, name domain.BoxName, start domain.ExecStart) (wire.BoxExecStarted, error) {
	b.asked, b.commands, b.starts = append(b.asked, id), append(b.commands, start.Command), append(b.starts, start)
	if len(b.startErrs) > 0 {
		err := b.startErrs[0]
		b.startErrs = b.startErrs[1:]
		return wire.BoxExecStarted{}, err
	}
	return execFour(name), b.execErr
}

func (b *fakeBoxes) BoxExecWait(_ context.Context, id domain.TaskID, name domain.BoxName, n, seconds int) (wire.BoxExecResult, error) {
	b.asked, b.execAsks = append(b.asked, id), append(b.execAsks, fmt.Sprintf("wait %s %d %d", name, n, seconds))
	time.Sleep(b.execWait)
	return b.answer(name), b.execErr
}

func (b *fakeBoxes) BoxExecKill(_ context.Context, id domain.TaskID, name domain.BoxName, n int) (wire.BoxExecResult, error) {
	b.asked, b.execAsks = append(b.asked, id), append(b.execAsks, fmt.Sprintf("kill %s %d", name, n))
	return b.answer(name), b.execErr
}

func (b *fakeBoxes) answer(name domain.BoxName) wire.BoxExecResult {
	got := b.result
	got.BoxExecStarted = execFour(name)
	return got
}

func execFour(name domain.BoxName) wire.BoxExecStarted {
	return wire.BoxExecStarted{N: 4, Log: "/share/box/" + string(name) + "/4.log", RC: "/share/box/" + string(name) + "/4.rc"}
}

func execPortal(t *testing.T, result wire.BoxExecResult) (*fakeBoxes, *httptest.Server) {
	t.Helper()
	b := &fakeBoxes{boxes: []domain.NamedBox{{Name: "web", State: domain.BoxReady}, {Name: "db", State: domain.BoxStopped}}, result: result}
	return b, mcpPortal(t, b, domain.Running)
}

var tookLine = regexp.MustCompile(` after \ds\n`)

// took drops the seconds a call took, which the fakes keep under one.
func took(text string) string { return tookLine.ReplaceAllString(text, " after Ts\n") }

func TestBoxExecGivesTheOutputAndExitCodeOfACommandThatEnds(t *testing.T) {
	b, srv := execPortal(t, wire.BoxExecResult{Ended: true, ExitCode: 3, Head: "hi\n", Bytes: 3})
	text, isErr := callTool(t, srv, "box_exec", map[string]any{"name": "web", "command": "sh -c 'echo hi; exit 3'"})
	if isErr || took(text) != "hi\nexit 3 after Ts\n" {
		t.Errorf("error %v, text %q", isErr, text)
	}
	if len(b.commands) != 1 || b.commands[0] != "sh -c 'echo hi; exit 3'" || b.execAsks[0] != "wait web 4 60" {
		t.Errorf("started %q, then asked %q", b.commands, b.execAsks)
	}
}

func TestAnExecTheKernelStoppedForMemorySaysSoAndThatTheBoxStillRuns(t *testing.T) {
	_, srv := execPortal(t, wire.BoxExecResult{Ended: true, ExitCode: 137, Memory: 805306368, Head: "eating\n", Bytes: 7})
	text, isErr := callTool(t, srv, "box_exec", map[string]any{"name": "web", "command": "tail /dev/zero"})
	want := ": stopped for memory, as commands in this Box may use 768 MiB. The Box and its Docker still run.\n"
	if isErr || !strings.HasPrefix(text, "eating\nexit 137 after ") || !strings.HasSuffix(text, want) {
		t.Errorf("error %v, text %q, want the exit code, then %q", isErr, text, want)
	}
}

func TestBoxExecSaysHowMuchOutputItLeftOutAndWhereTheWholeIs(t *testing.T) {
	_, srv := execPortal(t, wire.BoxExecResult{Ended: true, Head: "first\n", Tail: "last\n", Bytes: 100})
	text, _ := callTool(t, srv, "box_exec", map[string]any{"name": "web", "command": "make"})
	if want := "first\n[89 bytes left out, the whole output is in /share/box/web/4.log]\nlast\nexit 0 after Ts\n"; took(text) != want {
		t.Errorf("text %q, want %q", text, want)
	}
}

func TestBoxExecOfACommandStillRunningGivesItsIdAndHowToGoOn(t *testing.T) {
	_, srv := execPortal(t, wire.BoxExecResult{Head: "building\n", Bytes: 9})
	text, isErr := callTool(t, srv, "box_exec", map[string]any{"name": "web", "command": "make", "wait_seconds": 1})
	want := "building\nstill running after Ts, exec 4, log /share/box/web/4.log\n" +
		`box_exec_wait {"name":"web","exec":4,"after_bytes":9} shows what comes next; box_exec_kill {"name":"web","exec":4} stops it` + "\n"
	if isErr || strings.Replace(text, "after 0s,", "after Ts,", 1) != want {
		t.Errorf("error %v, text %q, want %q", isErr, text, want)
	}
}

// A command that ran over 5 minutes is not told as the seconds of the last wait: the runner's time for it is read.
func TestTheTimeOfACommandIsItsOwnAndNotThatOfTheWaitThatSawItEnd(t *testing.T) {
	_, srv := execPortal(t, wire.BoxExecResult{Ended: true, Head: "done\n", Bytes: 5, RanSeconds: 337})
	text, isErr := callTool(t, srv, "box_exec_wait", map[string]any{"name": "web", "exec": 4})
	if isErr || text != "done\nexit 0 after 337s\n" {
		t.Errorf("error %v, text %q, want the command's 337s", isErr, text)
	}
	_, srv = execPortal(t, wire.BoxExecResult{Head: "building\n", Bytes: 9, RanSeconds: 120})
	text, _ = callTool(t, srv, "box_exec_wait", map[string]any{"name": "web", "exec": 4, "wait_seconds": 0})
	if !strings.Contains(text, "still running after 120s, exec 4") {
		t.Errorf("text %q, want the running command's 120s", text)
	}
}

func TestBoxExecWaitsFrom0To300Seconds(t *testing.T) {
	b, srv := execPortal(t, wire.BoxExecResult{Ended: true})
	for _, s := range []int{0, 300} {
		if _, isErr := callTool(t, srv, "box_exec", map[string]any{"name": "web", "command": "true", "wait_seconds": s}); isErr {
			t.Errorf("wait_seconds %d refused", s)
		}
	}
	if b.execAsks[0] != "wait web 4 0" || b.execAsks[1] != "wait web 4 300" {
		t.Errorf("asked %q", b.execAsks)
	}
}

func TestTheExecToolsRefuseAWaitOver300Seconds(t *testing.T) {
	b, srv := execPortal(t, wire.BoxExecResult{Ended: true})
	for _, s := range []int{301, -1} {
		text, isErr := callTool(t, srv, "box_exec", map[string]any{"name": "web", "command": "true", "wait_seconds": s})
		if want := fmt.Sprintf("wait_seconds is 0 to 300, not %d\n", s); !isErr || text != want {
			t.Errorf("wait_seconds %d: error %v, text %q", s, isErr, text)
		}
		if _, isErr := callTool(t, srv, "box_exec_wait", map[string]any{"name": "web", "exec": 4, "wait_seconds": s}); !isErr {
			t.Errorf("box_exec_wait took wait_seconds %d", s)
		}
	}
	if len(b.commands) != 0 || len(b.execAsks) != 0 {
		t.Errorf("a refused wait reached the Box: %q, %q", b.commands, b.execAsks)
	}
}

func TestBoxExecWaitShowsOnlyTheOutputPastAfterBytes(t *testing.T) {
	cases := map[string]struct {
		result wire.BoxExecResult
		after  int
		text   string
	}{
		"within the whole": {wire.BoxExecResult{Ended: true, Head: "building\ndone\n", Bytes: 14}, 9, "done\nexit 0 after Ts\n"},
		"nothing new":      {wire.BoxExecResult{Head: "building\n", Bytes: 9}, 9, "still running after Ts, exec 4"},
		"within the tail":  {wire.BoxExecResult{Ended: true, Head: "first\n", Tail: "last\nend\n", Bytes: 100}, 96, "end\nexit 0 after Ts\n"},
		"between the two":  {wire.BoxExecResult{Ended: true, Head: "first\n", Tail: "last\n", Bytes: 100}, 50, "[45 bytes left out, the whole output is in /share/box/web/4.log]\nlast\nexit 0 after Ts\n"},
		"within the head":  {wire.BoxExecResult{Ended: true, Head: "first\n", Tail: "last\n", Bytes: 100}, 3, "st\n[89 bytes left out, the whole output is in /share/box/web/4.log]\nlast\nexit 0 after Ts\n"},
	}
	for name, c := range cases {
		b, srv := execPortal(t, c.result)
		text, isErr := callTool(t, srv, "box_exec_wait", map[string]any{"name": "web", "exec": 4, "after_bytes": c.after})
		if isErr || !strings.HasPrefix(strings.Replace(took(text), "after 0s,", "after Ts,", 1), c.text) {
			t.Errorf("%s: error %v, text %q, want %q", name, isErr, text, c.text)
		}
		if b.execAsks[0] != "wait web 4 60" {
			t.Errorf("%s: asked %q", name, b.execAsks)
		}
	}
}

func TestASlowExecTellsTheDeskItStillWaits(t *testing.T) {
	b, srv := execPortal(t, wire.BoxExecResult{Ended: true})
	b.execWait = 300 * time.Millisecond
	progress := make(chan *mcp.ProgressNotificationParams, 100)
	cs, err := desk(t, srv, "task.seven", func(p *mcp.ProgressNotificationParams) { progress <- p })
	if err != nil {
		t.Fatal(err)
	}
	p := &mcp.CallToolParams{Name: "box_exec", Arguments: map[string]any{"name": "web", "command": "make"}}
	p.SetProgressToken("exec-1")
	if text, isErr := textOf(t, cs, p); isErr || took(text) != "exit 0 after Ts\n" {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	var got []*mcp.ProgressNotificationParams
	for len(progress) > 0 {
		got = append(got, <-progress)
	}
	if len(got) < 3 {
		t.Fatalf("%d progress notifications during a 300ms exec told every 20ms", len(got))
	}
	for i, n := range got {
		if n.ProgressToken != "exec-1" || !strings.HasPrefix(n.Message, "exec 4 in Box web running, ") {
			t.Errorf("notification %d: %+v", i, n)
		}
	}
}

func TestBoxExecKillGivesTheKilledExecsResult(t *testing.T) {
	b, srv := execPortal(t, wire.BoxExecResult{Ended: true, ExitCode: 143, Head: "hi\n", Bytes: 3})
	text, isErr := callTool(t, srv, "box_exec_kill", map[string]any{"name": "web", "exec": 4})
	if isErr || took(text) != "hi\nexit 143 after Ts\n" || b.execAsks[0] != "kill web 4" {
		t.Errorf("error %v, text %q, asked %q", isErr, text, b.execAsks)
	}
}

func TestAKillAnOlderRunnerLeavesWithNoExitCodeSaysSoWithoutBlamingTheBox(t *testing.T) {
	_, srv := execPortal(t, wire.BoxExecResult{Head: "partial\n", Bytes: 8})
	text, isErr := callTool(t, srv, "box_exec_kill", map[string]any{"name": "web", "exec": 4})
	if isErr || text != "partial\nno exit code was recorded for exec 4\n" {
		t.Errorf("error %v, text %q", isErr, text)
	}
}

func TestTheExecToolsSayAnExecTheRunnerCallsGoneWasLostWhenTheBoxRestarted(t *testing.T) {
	const want = "partial\nlost when the Box restarted: exec 4 has no exit code. Run it again with box_exec.\n"
	for tool, args := range map[string]map[string]any{
		"box_exec":      {"name": "web", "command": "make"},
		"box_exec_wait": {"name": "web", "exec": 4},
		"box_exec_kill": {"name": "web", "exec": 4},
	} {
		t.Run(tool, func(t *testing.T) {
			_, srv := execPortal(t, wire.BoxExecResult{Gone: true, Head: "partial\n", Bytes: 8})
			text, isErr := callTool(t, srv, tool, args)
			if isErr || text != want || strings.Contains(text, "still running") {
				t.Errorf("error %v, text %q, want %q", isErr, text, want)
			}
		})
	}
}

func TestTheExecToolsRefuseInPlainText(t *testing.T) {
	cases := map[string]struct {
		args map[string]any
		err  error
		text string
	}{
		"a Box the task never made": {map[string]any{"name": "api", "exec": 4}, nil, "this task has no Box api; box_start it\n"},
		"a stopped Box":             {map[string]any{"name": "db", "exec": 4}, nil, "Box db is stopped; box_start it\n"},
		"an unknown exec": {
			map[string]any{"name": "web", "exec": 9},
			fmt.Errorf("wait for exec 9: %w", &wire.Error{Code: wire.CodeRefused, Msg: "Box web has no exec 9"}), "Box web has no exec 9\n",
		},
		"a runner before exec": {
			map[string]any{"name": "web", "exec": 4},
			fmt.Errorf("box of 7: its runner speaks protocol 6: %w", domain.ErrOldRunner), "this task's runner is too old for exec; the box command still works for it\n",
		},
	}
	for name, c := range cases {
		for _, tool := range []string{"box_exec", "box_exec_wait", "box_exec_kill"} {
			b, srv := execPortal(t, wire.BoxExecResult{Ended: true})
			b.execErr = c.err
			args := map[string]any{"name": c.args["name"], "exec": c.args["exec"]}
			if tool == "box_exec" {
				args = map[string]any{"name": c.args["name"], "command": "true"}
			}
			if text, isErr := callTool(t, srv, tool, args); !isErr || text != c.text {
				t.Errorf("%s, %s: error %v, text %q, want %q", name, tool, isErr, text, c.text)
			}
		}
	}
}

func TestAnExecCallTheBoxCutShortSaysWhatToCallNext(t *testing.T) {
	cut := "The Box did not answer.\n"
	cases := map[string]struct {
		args map[string]any
		text string
	}{
		"box_exec_wait": {map[string]any{"name": "web", "exec": 4, "after_bytes": 7}, cut + `box_exec_wait {"name":"web","exec":4,"after_bytes":7} again` + "\n"},
		"box_exec_kill": {map[string]any{"name": "web", "exec": 4}, cut + `box_exec_kill {"name":"web","exec":4} again` + "\n"},
	}
	for tool, c := range cases {
		b, srv := execPortal(t, wire.BoxExecResult{})
		b.execErr = errors.New("link: read frame header: EOF")
		if text, isErr := callTool(t, srv, tool, c.args); !isErr || text != c.text {
			t.Errorf("%s: error %v, text %q, want %q", tool, isErr, text, c.text)
		}
	}
}

var errCut = errors.New("link: read frame header: EOF")

func TestACutStartIsAskedAgainWithItsTokenAndItsExecIsWaitedFor(t *testing.T) {
	b, srv := execPortal(t, wire.BoxExecResult{Ended: true, Head: "hi\n", Bytes: 3})
	b.startErrs = []error{errCut}
	text, isErr := callTool(t, srv, "box_exec", map[string]any{"name": "web", "command": "make"})
	if isErr || took(text) != "hi\nexit 0 after Ts\n" {
		t.Errorf("error %v, text %q, want how the command ended", isErr, text)
	}
	if len(b.starts) != 2 || b.starts[0].Repeat || !b.starts[1].Repeat || b.starts[1].Command != "make" || b.starts[0].Token != b.starts[1].Token || !domain.IsExecToken(b.starts[0].Token) {
		t.Errorf("started %+v, want one start, then a repeat of it with the same token", b.starts)
	}
	if _, isErr := callTool(t, srv, "box_exec", map[string]any{"name": "web", "command": "make"}); isErr || b.starts[2].Token == b.starts[0].Token {
		t.Errorf("error %v, a second call started %+v, want a token of its own", isErr, b.starts[2])
	}
}

var againLine = regexp.MustCompile("^The Box did not answer.\nthe command may have started, and no exec id came back\n" +
	`box_exec with the same name and command and "again":"([0-9a-f]{32})" finds it, or starts it if it never started` + "\n$")

func TestAStartCutTwiceGivesATokenThatAsksAgainForTheSameStart(t *testing.T) {
	for name, wait := range map[string]int{"the repeat is cut too": 60, "no time is left to repeat": 0} {
		b, srv := execPortal(t, wire.BoxExecResult{Ended: true})
		b.execErr = errCut
		text, isErr := callTool(t, srv, "box_exec", map[string]any{"name": "web", "command": "make", "wait_seconds": wait})
		m := againLine.FindStringSubmatch(text)
		if !isErr || m == nil || m[1] != b.starts[0].Token {
			t.Fatalf("%s: error %v, text %q, started %+v", name, isErr, text, b.starts)
		}
		if repeated := len(b.starts) > 1; repeated != (wait > 0) {
			t.Errorf("%s: started %d times", name, len(b.starts))
		}
		b.execErr, b.starts = nil, nil
		text, isErr = callTool(t, srv, "box_exec", map[string]any{"name": "web", "command": "make", "again": m[1]})
		if isErr || took(text) != "exit 0 after Ts\n" || len(b.starts) != 1 || b.starts[0] != (domain.ExecStart{Command: "make", Token: m[1], Repeat: true}) {
			t.Errorf("%s: error %v, text %q, started %+v, want a repeat of the cut start", name, isErr, text, b.starts)
		}
	}
}

func TestARefusedRepeatStillSaysTheCommandMayHaveStarted(t *testing.T) {
	b, srv := execPortal(t, wire.BoxExecResult{Ended: true})
	b.startErrs = []error{errCut, &wire.Error{Code: wire.CodeRefused, Msg: "Box web is stopped"}}
	text, isErr := callTool(t, srv, "box_exec", map[string]any{"name": "web", "command": "make"})
	if !isErr || !strings.HasPrefix(text, "Box web is stopped\nthe command may have started, and no exec id came back\n") {
		t.Errorf("error %v, text %q", isErr, text)
	}
}

func TestACutStartOnAnOlderRunnerIsNotAskedAgain(t *testing.T) {
	b, srv := execPortal(t, wire.BoxExecResult{Ended: true})
	b.startErrs = []error{fmt.Errorf("exec in the Box: %w: %w", domain.ErrNoExecToken, errCut)}
	text, isErr := callTool(t, srv, "box_exec", map[string]any{"name": "web", "command": "make"})
	if want := "The Box did not answer.\nthe command may have started, and no exec id came back\n"; !isErr || text != want || len(b.starts) != 1 {
		t.Errorf("error %v, text %q, started %+v, want %q and one start", isErr, text, b.starts, want)
	}
}

func TestBoxExecRefusesAnAgainThatIsNoToken(t *testing.T) {
	b, srv := execPortal(t, wire.BoxExecResult{Ended: true})
	text, isErr := callTool(t, srv, "box_exec", map[string]any{"name": "web", "command": "make", "again": "../1"})
	if !isErr || text != "again is the token a cut box_exec gave, or left out\n" || len(b.starts) != 0 {
		t.Errorf("error %v, text %q, started %+v", isErr, text, b.starts)
	}
}

func TestAnExecLongerThanTheServersTimeoutsAnswersAcrossAHop(t *testing.T) {
	far := &fakeBoxes{boxes: []domain.NamedBox{{Name: "web", State: domain.BoxReady}}, result: wire.BoxExecResult{Ended: true, Head: "hi\n", Bytes: 3}, execWait: 300 * time.Millisecond}
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{Boxes: far, Terms: holderTerms{}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running}}})
	if err != nil {
		t.Fatal(err)
	}
	holder := timedServer(t, h)
	near := &fakeBoxes{boxes: far.boxes}
	nh, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{
		Boxes: near, TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{},
		Terms: holderTerms{holder: holder.URL}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running}},
	})
	if err != nil {
		t.Fatal(err)
	}
	text, isErr := callTool(t, timedServer(t, nh), "box_exec", map[string]any{"name": "web", "command": "make"})
	if isErr || took(text) != "hi\nexit 0 after Ts\n" || len(far.commands) != 1 || len(near.commands) != 0 {
		t.Errorf("error %v, text %q; the holder ran %q, this replica %q", isErr, text, far.commands, near.commands)
	}
}
