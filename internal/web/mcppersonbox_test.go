package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

func TestBoxListHoldsWhatTheBoxesApiHoldsForEachCaller(t *testing.T) {
	g := newPersonRig()
	k := &heldKeeper{boxes: []domain.Box{
		{ID: 1, Key: "box-1", Owner: "github.com/mia", Name: "api", Host: "m1", State: domain.HeldBoxRunning},
		{ID: 2, Key: "box-2", Owner: "github.com/ben", Name: "docs", Host: "m1", State: domain.HeldBoxAsleep},
	}}
	task := domain.BoxedTask{
		Task: domain.Task{ID: "11", Repo: shopWeb, Prompt: "Fix the cart", StartedBy: "github.com/mia", State: domain.Running, Runner: "m1"},
		Rows: []domain.EventRow{boxRowOf(1, "", domain.BoxReady)},
	}
	srv := g.toolPortal(t, func(_ *Config, d *Deps) { d.HeldBoxes, d.BoxList = k, boxesOf{task} })
	for _, who := range []string{"mia", "ben"} {
		code, page := status(t, "GET", srv.URL, who+".session", "/api/boxes", "")
		text, isErr := asPerson(t, srv, who+".session", "box_list", map[string]any{})
		if code != 200 || isErr {
			t.Fatalf("%s: page %d, tool error %v: %s", who, code, isErr, text)
		}
		var want, got struct{ Boxes []jsonBox }
		if json.Unmarshal([]byte(page), &want) != nil || json.Unmarshal([]byte(text), &got) != nil {
			t.Fatalf("%s: page %q, tool %q", who, page, text)
		}
		if len(want.Boxes) < 2 || !equalBoxes(got.Boxes, want.Boxes) {
			t.Errorf("%s: box_list %+v, page %+v", who, got.Boxes, want.Boxes)
		}
	}
}

func equalBoxes(a, b []jsonBox) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// apiSays is what a call of the JSON API answers: the status and its one sentence, or its body when it has none.
func apiSays(t *testing.T, srv string, token, method, path, body string) (int, string) {
	t.Helper()
	code, text := status(t, method, srv, token, path, body)
	var sent struct{ Error string }
	if json.Unmarshal([]byte(text), &sent) == nil && sent.Error != "" {
		return code, sent.Error
	}
	return code, strings.TrimSpace(text)
}

func miasBox(state domain.HeldBoxState) *heldKeeper {
	return &heldKeeper{boxes: []domain.Box{{ID: 1, Key: "box-1", Owner: "github.com/mia", Name: "api", Host: "m1", State: state}}}
}

type heldCall struct {
	tool, method, path, body string
	args                     map[string]any
}

var heldCalls = []heldCall{
	{"box_new", http.MethodPost, "/api/boxes", `{"name":"web"}`, map[string]any{"name": "web"}},
	{"box_new", http.MethodPost, "/api/boxes", `{"name":"web","sleep_after":"1h"}`, map[string]any{"name": "web", "sleep_after": "1h"}},
	{"box_sleep", http.MethodPost, "/api/boxes/api/sleep", "", map[string]any{"name": "api"}},
	{"box_start", http.MethodPost, "/api/boxes/api/start", "", map[string]any{"name": "api"}},
	{"box_delete", http.MethodDelete, "/api/boxes/api", "", map[string]any{"name": "api"}},
}

// callAll makes every call of heldCalls on a portal over k, through the tools or the API.
func callAll(t *testing.T, k *heldKeeper, tool bool) {
	t.Helper()
	srv := newPersonRig().toolPortal(t, func(_ *Config, d *Deps) { d.HeldBoxes, d.BoxList = k, boxesOf{} })
	for _, c := range heldCalls {
		if !tool {
			if code, text := apiSays(t, srv.URL, "mia.session", c.method, c.path, c.body); code >= 400 {
				t.Fatalf("%s: %d %s", c.path, code, text)
			}
		} else if text, isErr := asPerson(t, srv, "mia.session", c.tool, c.args); isErr {
			t.Fatalf("%s: %s", c.tool, text)
		}
	}
}

func TestBoxToolsAskWhatTheBoxesApiAsks(t *testing.T) {
	viaAPI, viaTools := miasBox(domain.HeldBoxRunning), miasBox(domain.HeldBoxRunning)
	callAll(t, viaAPI, false)
	callAll(t, viaTools, true)
	if len(viaAPI.asked) != len(heldCalls) || !slices.Equal(viaAPI.asked, viaTools.asked) {
		t.Errorf("the API asked %q, the tools asked %q", viaAPI.asked, viaTools.asked)
	}
}

func TestBoxToolsRefuseInTheWordsOfTheBoxesApi(t *testing.T) {
	for _, err := range []error{
		domain.ErrExists, domain.BoxRefusal("No host has a free slot for Box web."), domain.ErrTaskSSHName, domain.ErrBadBoxName, domain.ErrNotBoxOwner,
	} {
		k := miasBox(domain.HeldBoxRunning)
		k.err = err
		srv := newPersonRig().toolPortal(t, func(_ *Config, d *Deps) { d.HeldBoxes, d.BoxList = k, boxesOf{} })
		for _, c := range heldCalls {
			code, want := apiSays(t, srv.URL, "mia.session", c.method, c.path, c.body)
			text, isErr := asPerson(t, srv, "mia.session", c.tool, c.args)
			if code < 400 || want == "" || !isErr || text != want+"\n" {
				t.Errorf("%s with %v: the API said %d %q, the tool %v %q", c.tool, err, code, want, isErr, text)
			}
		}
	}
}

func TestBoxNewAnswersTheBoxAsTheApiDoesAndRefusesASleepAfterTheApiRefuses(t *testing.T) {
	srv := newPersonRig().toolPortal(t, func(_ *Config, d *Deps) { d.HeldBoxes, d.BoxList = miasBox(domain.HeldBoxRunning), boxesOf{} })
	_, want := apiSays(t, srv.URL, "mia.session", http.MethodPost, "/api/boxes", `{"name":"web"}`)
	text, isErr := asPerson(t, srv, "mia.session", "box_new", map[string]any{"name": "web"})
	if isErr || strings.TrimSpace(text) != want || !strings.Contains(text, `"name":"web"`) {
		t.Errorf("box_new: error %v, %q, want the API's %q", isErr, text, want)
	}
	code, want := apiSays(t, srv.URL, "mia.session", http.MethodPost, "/api/boxes", `{"sleep_after":"soon"}`)
	text, isErr = asPerson(t, srv, "mia.session", "box_new", map[string]any{"sleep_after": "soon"})
	if code != http.StatusBadRequest || !isErr || text != want+"\n" {
		t.Errorf("a bad sleep_after: the API said %d %q, the tool %v %q", code, want, isErr, text)
	}
}

// personExec is a portal with a held Box api of mia's in state, task 41 of mia's repository running, and the Boxes of a
// desk that answer every exec with result.
func personExec(t *testing.T, state domain.HeldBoxState, result wire.BoxExecResult, tune ...func(*Config, *Deps)) (usedKeeper, *fakeBoxes, *httptest.Server) {
	t.Helper()
	_, k, b, srv := personExecRig(t, state, result, tune...)
	return k, b, srv
}

func personExecRig(t *testing.T, state domain.HeldBoxState, result wire.BoxExecResult, tune ...func(*Config, *Deps)) (*personRig, usedKeeper, *fakeBoxes, *httptest.Server) {
	t.Helper()
	g := newPersonRig()
	g.preload(t, "41", shopWeb, "github.com/mia")
	g.setState("41", domain.Running)
	k := usedKeeper{heldKeeper: miasBox(state), used: make(chan domain.TaskID, 8)}
	b := &fakeBoxes{result: result}
	return g, k, b, g.toolPortal(t, func(c *Config, d *Deps) {
		d.HeldBoxes, d.BoxList, d.Boxes, d.SSH = k, boxesOf{}, b, &heldLinks{}
		for _, f := range tune {
			f(c, d)
		}
	})
}

var ended = wire.BoxExecResult{Ended: true, Head: "hi\n", Bytes: 3}

func TestAMakerRunsACommandInTheirOwnBoxWithNoTaskWorkingInIt(t *testing.T) {
	k, b, srv := personExec(t, domain.HeldBoxRunning, ended)
	text, isErr := asPerson(t, srv, "mia.session", "box_exec", map[string]any{"name": "api", "command": "echo hi"})
	if isErr || took(text) != "hi\nexit 0 after Ts\n" {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	if !slices.Equal(b.asked, []domain.TaskID{"box-1", "box-1"}) || b.commands[0] != "echo hi" || b.execAsks[0] != "wait main 4 60" {
		t.Errorf("asked %v, commands %q, then %q", b.asked, b.commands, b.execAsks)
	}
	if k.next(time.Second) != "box-1" {
		t.Errorf("the exec was not noted as use of box-1")
	}
}

func TestSomeoneElseIsRefusedAnExecWithTheWordsOfTheSSHDoor(t *testing.T) {
	_, b, srv := personExec(t, domain.HeldBoxRunning, ended)
	for _, name := range []string{"api", "api.moor", "nobody", "t99"} {
		code, want := apiSays(t, srv.URL, "ben.session", http.MethodGet, "/api/ssh/"+name, "")
		text, isErr := asPerson(t, srv, "ben.session", "box_exec", map[string]any{"name": name, "command": "echo hi"})
		if code != http.StatusNotFound || !isErr || text != want+"\n" {
			t.Errorf("%s: ssh said %d %q, box_exec %v %q", name, code, want, isErr, text)
		}
	}
	if len(b.commands) != 0 {
		t.Errorf("a refused caller started %q", b.commands)
	}
}

func TestAnExecWakesAnAsleepBoxOfTheCallerFirstAndRefusesWhenTheHostHasNoRoom(t *testing.T) {
	k, b, srv := personExec(t, domain.HeldBoxAsleep, ended)
	if text, isErr := asPerson(t, srv, "mia.session", "box_exec", map[string]any{"name": "api", "command": "echo hi"}); isErr || !strings.HasPrefix(text, "hi\n") {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	if !slices.Equal(k.asked, []string{"wake box-1"}) || len(b.commands) != 1 {
		t.Errorf("woke %q, started %q", k.asked, b.commands)
	}
	k.err = domain.BoxRefusal("No host has a free slot for Box api.")
	text, isErr := asPerson(t, srv, "mia.session", "box_exec", map[string]any{"name": "api", "command": "echo again"})
	if !isErr || text != "No host has a free slot for Box api.\n" || len(b.commands) != 1 {
		t.Errorf("with no room: error %v, %q, started %q", isErr, text, b.commands)
	}
}

// boxesUp reports task id's Boxes names ready, as its box starts do.
func boxesUp(t *testing.T, svc *task.Service, id domain.TaskID, names ...domain.BoxName) {
	t.Helper()
	reports := []task.Report{{Kind: task.SlotTaken, Runner: "m1"}, {Kind: task.PartsUp, Run: 1, Runner: "m1"}}
	for _, n := range names {
		reports = append(reports, task.Report{Kind: task.BoxMoved, Run: 1, Box: domain.BoxReady, BoxName: n})
	}
	for _, r := range reports {
		if _, err := svc.Report(context.Background(), id, r); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAnExecOnTheReplicaWithoutTheLinkWakesTheAsleepBoxOnTheHolderAndRunsTheCommand(t *testing.T) {
	far, _, holder := personExec(t, domain.HeldBoxAsleep, ended)
	near, nearBoxes, srv := personExec(t, domain.HeldBoxAsleep, ended, func(_ *Config, d *Deps) { d.Terms = farTerms{holder: holder.URL} })
	text, isErr := asPerson(t, srv, "mia.session", "box_exec", map[string]any{"name": "api", "command": "cat /workspace/kept.txt"})
	if isErr || !strings.HasPrefix(text, "hi\n") {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	if len(near.asked) != 0 || !slices.Equal(far.asked, []string{"wake box-1"}) || len(nearBoxes.commands) != 0 {
		t.Errorf("woke %q here and %q on the holder; started here %q", near.asked, far.asked, nearBoxes.commands)
	}
}

func TestAnExecWhoseWakeTheHostRefusesAnswersTheSSHDoorsSentence(t *testing.T) {
	for _, c := range []struct {
		name  string
		terms func(*Deps)
		err   error
	}{
		{"no slot", func(*Deps) {}, domain.BoxRefusal("No free slot to wake Box api. engine-03 holds 2 Boxes.")},
		{"host away", func(d *Deps) { d.Terms = &heldLinks{holderErr: domain.ErrLinkMoving} }, nil},
	} {
		k, b, srv := personExec(t, domain.HeldBoxAsleep, ended, func(cfg *Config, d *Deps) {
			cfg.RelinkWait, d.Machines = time.Millisecond, boxHosts{}
			c.terms(d)
		})
		k.err = c.err
		_, want := apiSays(t, srv.URL, "mia.session", http.MethodGet, "/api/ssh/api", "")
		k.err = c.err
		text, isErr := asPerson(t, srv, "mia.session", "box_exec", map[string]any{"name": "api", "command": "echo hi"})
		if !isErr || text != want+"\n" || len(b.commands) != 0 || strings.Contains(text, "main") || strings.Contains(text, "thread") {
			t.Errorf("%s: ssh said %q, box_exec %v %q, started %q", c.name, want, isErr, text, b.commands)
		}
	}
}

func TestATaskNumberRunsACommandInTheBoxesOfATaskTheCallerMaySee(t *testing.T) {
	g, _, b, srv := personExecRig(t, domain.HeldBoxRunning, ended)
	boxesUp(t, g.svc, "41", domain.MainBox, "base")
	for name, want := range map[string]string{"t41": "wait main 4 60", "t41-base": "wait base 4 60"} {
		b.commands, b.execAsks = nil, nil
		text, isErr := asPerson(t, srv, "mia.session", "box_exec", map[string]any{"name": name, "command": "echo hi"})
		if isErr || !strings.HasPrefix(text, "hi\n") || len(b.execAsks) != 1 || b.execAsks[0] != want || b.asked[0] != "41" {
			t.Errorf("%s: error %v, %q, asked %v then %q", name, isErr, text, b.asked, b.execAsks)
		}
	}
	text, isErr := asPerson(t, srv, "cy.session", "box_exec", map[string]any{"name": "t41", "command": "echo hi"})
	if _, want := apiSays(t, srv.URL, "cy.session", http.MethodGet, "/api/ssh/t41", ""); !isErr || text != want+"\n" || want != "no Box t41, or you may not enter it" {
		t.Errorf("someone who may not see task 41: error %v, %q, ssh said %q", isErr, text, want)
	}
}

func TestATaskBeforeItsFirstBoxStartTakesNoCommandByItsNameAndItsHeldBoxStillDoes(t *testing.T) {
	g, _, b, srv := personExecRig(t, domain.HeldBoxRunning, ended)
	if _, err := g.svc.StartByPerson(context.Background(), task.StartInput{ID: "42", Repo: shopWeb, Prompt: "p", By: "github.com/mia", InBox: "box-1"}); err != nil {
		t.Fatal(err)
	}
	g.setState("42", domain.Running)
	for _, name := range []string{"t41", "t42"} {
		code, want := apiSays(t, srv.URL, "mia.session", http.MethodGet, "/api/ssh/"+name, "")
		text, isErr := asPerson(t, srv, "mia.session", "box_exec", map[string]any{"name": name, "command": "echo hi"})
		if code != http.StatusConflict || want != "this task has no Box main" || !isErr || text != want+"\n" {
			t.Errorf("%s: ssh said %d %q, box_exec %v %q", name, code, want, isErr, text)
		}
	}
	if len(b.commands) != 0 {
		t.Fatalf("a task with no Box started %q", b.commands)
	}
	if text, isErr := asPerson(t, srv, "mia.session", "box_exec", map[string]any{"name": "api", "command": "echo hi"}); isErr || !strings.HasPrefix(text, "hi\n") || b.asked[0] != "box-1" {
		t.Errorf("Box api by its name: error %v, %q, asked %v", isErr, text, b.asked)
	}
}

func TestExecWaitAndKillReachTheExecBoxExecStarted(t *testing.T) {
	k, b, srv := personExec(t, domain.HeldBoxRunning, wire.BoxExecResult{Head: "tick\n", Bytes: 5})
	text, isErr := asPerson(t, srv, "mia.session", "box_exec", map[string]any{"name": "api", "command": "sleep 99", "wait_seconds": 0})
	if isErr || !strings.Contains(text, `still running after 0s, exec 4`) || !strings.Contains(text, `box_exec_wait {"name":"api","exec":4,"after_bytes":5}`) {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	text, isErr = asPerson(t, srv, "mia.session", "box_exec_wait", map[string]any{"name": "api", "exec": 4, "wait_seconds": 7, "after_bytes": 5})
	if isErr || !strings.Contains(text, "still running after") {
		t.Fatalf("wait: error %v, text %q", isErr, text)
	}
	b.result = wire.BoxExecResult{Ended: true, ExitCode: 137, Head: "tick\n", Bytes: 5}
	text, isErr = asPerson(t, srv, "mia.session", "box_exec_kill", map[string]any{"name": "api", "exec": 4})
	if isErr || took(text) != "tick\nexit 137 after Ts\n" {
		t.Fatalf("kill: error %v, text %q", isErr, text)
	}
	want := []string{"wait main 4 0", "wait main 4 7", "kill main 4"}
	if !slices.Equal(b.execAsks, want) || !slices.Equal(b.asked, []domain.TaskID{"box-1", "box-1", "box-1", "box-1"}) {
		t.Errorf("asked %v then %q, want %q", b.asked, b.execAsks, want)
	}
	if k.next(time.Second) != "box-1" {
		t.Errorf("no use of box-1 was noted")
	}
}

func TestAnExecInABoxThatIsNotUpIsRefusedInTheWordsOfTheSSHDoor(t *testing.T) {
	for _, state := range []domain.HeldBoxState{domain.HeldBoxCreating, domain.HeldBoxFailed, domain.HeldBoxStopped} {
		_, b, srv := personExec(t, state, ended)
		code, want := apiSays(t, srv.URL, "mia.session", http.MethodGet, "/api/ssh/api", "")
		for tool, args := range map[string]map[string]any{
			"box_exec": {"name": "api", "command": "echo hi"}, "box_exec_wait": {"name": "api", "exec": 1}, "box_exec_kill": {"name": "api", "exec": 1},
		} {
			text, isErr := asPerson(t, srv, "mia.session", tool, args)
			if code != http.StatusConflict || want == "" || !isErr || strings.TrimSpace(text) != want {
				t.Errorf("%s in a %s Box: ssh said %d %q, the tool %v %q", tool, state, code, want, isErr, text)
			}
		}
		if len(b.commands) != 0 || len(b.execAsks) != 0 {
			t.Errorf("a %s Box was asked %q then %q", state, b.commands, b.execAsks)
		}
	}
}

func TestAWaitOrAKillOnAnAsleepBoxAnswersASentenceAndLeavesItAsleep(t *testing.T) {
	k, b, srv := personExec(t, domain.HeldBoxAsleep, ended)
	for _, tool := range []string{"box_exec_wait", "box_exec_kill"} {
		text, isErr := asPerson(t, srv, "mia.session", tool, map[string]any{"name": "api", "exec": 1})
		if !isErr || text != "Box api is asleep; box_start wakes it as it was\n" {
			t.Errorf("%s: error %v, %q", tool, isErr, text)
		}
	}
	if len(k.asked) != 0 || len(b.execAsks) != 0 {
		t.Errorf("the Box was woken %q or asked %q", k.asked, b.execAsks)
	}
}

func TestAPersonWithNoHeldBoxesSeesBoxListAlone(t *testing.T) {
	srv := newPersonRig().toolPortal(t, func(_ *Config, d *Deps) { d.BoxList = boxesOf{} })
	got, err := agent(t, srv, "mia.session").ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range got.Tools {
		if strings.HasPrefix(tool.Name, "box_") {
			names = append(names, tool.Name)
		}
	}
	if !slices.Equal(names, []string{"box_list"}) {
		t.Errorf("with no held Boxes a person is offered %v", names)
	}
}
