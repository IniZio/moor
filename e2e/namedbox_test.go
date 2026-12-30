package e2e

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func newNamedBoxTask(t *testing.T, env ...string) *lazyTask {
	t.Helper()
	return newLazyTask(t, lazyOpts{runner: []string{"-slots", "4"}, env: env})
}

// call is a script line that has the stand-in call a tool with args, as the agent does.
func call(tool string, args map[string]any) string {
	if len(args) == 0 {
		return "tool " + tool + "\n"
	}
	b, _ := json.Marshal(args)
	return "tool " + tool + " " + string(b) + "\n"
}

// held ends a script with a wait no one answers, so the stand-in, and with it the task, runs until the test ends it.
const held = "wait the-test-ends-the-task\n"

// answer is what a tool call the stand-in made came to, as the model reads it.
type answer struct {
	text  string
	error bool
}

var playRecord = regexp.MustCompile(`(?m)^(tool \S+ rc=\d+ |publish rc=|heard )`)

// answers are the tool calls in the stand-in's record, as far as each is whole.
func answers(played string) []answer {
	var got []answer
	starts := playRecord.FindAllStringIndex(played, -1)
	for i, s := range starts {
		end := len(played)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		rec := played[s[0]:end]
		if !strings.HasPrefix(rec, "tool ") {
			continue
		}
		var r struct {
			Result struct {
				Content []struct{ Text string }
				IsError bool
			}
		}
		at, last := strings.Index(rec, `{"jsonrpc"`), strings.LastIndex(rec, "}")
		if at < 0 || last < at || json.Unmarshal([]byte(rec[at:last+1]), &r) != nil || len(r.Result.Content) == 0 {
			return got
		}
		got = append(got, answer{text: r.Result.Content[0].Text, error: r.Result.IsError})
	}
	return got
}

// playTools has the stand-in play script and gives the answers of its first n tool calls.
func playTools(t *testing.T, desk, script string, n int) []answer {
	t.Helper()
	deskWrite(t, desk, "/desk/script", script)
	deskWrite(t, desk, "/desk/go", "")
	var played string
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("the stand-in's record:\n%s", played)
		}
	})
	var got []answer
	standinWait(t, desk, 5*time.Minute, fmt.Sprintf("%d tool calls by the stand-in", n), func() bool {
		played = playOut(t, desk)
		got = answers(played)
		return len(got) >= n
	})
	return got
}

// listed reads box_list's answer: each Box's state by its name.
func listed(a answer) map[string]string {
	states := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(a.text), "\n") {
		if name, state, ok := strings.Cut(strings.TrimSpace(l), " "); ok {
			states[name] = strings.TrimSpace(state)
		}
	}
	return states
}

func wantText(t *testing.T, what string, a answer, pattern string) {
	t.Helper()
	if a.error || !regexp.MustCompile(pattern).MatchString(a.text) {
		t.Errorf("%s answered %q (error %v), want %s", what, a.text, a.error, pattern)
	}
}

const apiServe = `mkdir -p /tmp/api && echo api-says-hi > /tmp/api/index.html && cd /tmp/api && setsid -f python3 -m http.server 3000 >/dev/null 2>&1`

// boxContainerStates are the name and Docker state of each named Box container whose name starts with box, as "name state";
// the task's Box proxy and the main Box are not among them.
func boxContainerStates(t *testing.T, box string) []string {
	t.Helper()
	out := mustRun(t, "docker", "ps", "-a", "--filter", "name=^"+box+"-", "--format", "{{.Names}} {{.State}}")
	return strings.Split(strings.TrimSpace(out), "\n")
}

func TestNamedBoxWebLoadsAPageFromBoxAPIAndPublishesIt(t *testing.T) {
	l := newNamedBoxTask(t, "PORTAL_KEEP_WINDOW=90s")
	desk := l.name("desk")
	deskWrite(t, desk, "/share/tmp/api.html", `<p>Box web loaded api:3000.</p><img src="api.png">`)
	got := playTools(t, desk, call("box_start", map[string]any{"name": "api"})+
		call("box_exec", map[string]any{"name": "api", "command": apiServe})+
		call("box_start", map[string]any{"name": "web"})+
		call("box_exec", map[string]any{"name": "api", "command": "curl -sf --retry 60 --retry-connrefused --retry-delay 1 http://localhost:3000/"})+
		call("box_exec", map[string]any{"name": "web", "command": "curl -sS --retry 60 --retry-all-errors --retry-delay 1 -w ' http=%{http_code}' http://api:3000/"})+
		call("box_exec", map[string]any{"name": "web", "command": "agent-browser open http://api:3000/ >/dev/null && agent-browser get text body && agent-browser screenshot /share/tmp/api.png >/dev/null"})+
		"publish /share/tmp/api.html Box web loaded the page Box api serves on port 3000.\n", 6)
	wantText(t, "box_start api", got[0], `^api ready in `)
	wantText(t, "box_exec api serving", got[1], `^exit 0 after `)
	wantText(t, "box_start web", got[2], `^web ready in `)
	wantText(t, "box_exec api fetching its own port 3000", got[3], `^api-says-hi\nexit 0 after `)
	wantText(t, "box_exec web fetching http://api:3000", got[4], `^api-says-hi\n http=200\n?exit 0 after `)
	wantText(t, "the browser in Box web reading http://api:3000", got[5], `api-says-hi`)
	standinWait(t, desk, time.Minute, "the stand-in's publish", func() bool {
		played := playOut(t, desk)
		return strings.Contains(played, "publish rc=")
	})
	if n := len(l.rows(t, domain.KindPublished)); n != 1 {
		t.Errorf("%d published rows, want 1", n)
	}
	eventually(t, 2*time.Minute, "the task done", taskIs(t, l.db, l.id, domain.Done))
	eventually(t, time.Minute, "every Box of the done task asleep", func() bool {
		boxes := domain.BoxStatesOf(l.rows(t, domain.KindBox))
		return len(boxes) == 2 && !slices.ContainsFunc(boxes, func(b domain.NamedBox) bool { return b.State != domain.BoxAsleep })
	})
	if states := boxContainerStates(t, l.name("box")); len(states) != 2 || slices.ContainsFunc(states, func(s string) bool { return !strings.HasSuffix(s, " paused") }) {
		t.Errorf("the done task's Box containers %q, want both paused", states)
	}
	for _, s := range boxContainerStates(t, l.name("box")) {
		name, _, _ := strings.Cut(s, " ")
		t.Logf("%s holds %s", name, strings.TrimSpace(mustRun(t, "docker", "stats", "--no-stream", "--format", "{{.MemUsage}}", name)))
	}
	endKeepWindow(t, l.svc, l.id)
	eventually(t, 2*time.Minute, "the done task released", func() bool { return len(remaining(t, l.prefix)) == 0 })
}

func TestTheAgentStartsMainRunsInItAndStopsIt(t *testing.T) {
	l := newNamedBoxTask(t)
	got := playTools(t, l.name("desk"), call("box_start", map[string]any{"name": "main"})+
		call("box_exec", map[string]any{"name": "main", "command": "echo in-main"})+
		call("box_stop", map[string]any{"name": "main"})+call("box_list", nil)+held, 4)
	wantText(t, "box_start main", got[0], `^main ready in `)
	wantText(t, "box_exec main", got[1], `^in-main\nexit 0 after \d+s\n$`)
	wantText(t, "box_stop main", got[2], `^main stopped\n$`)
	if list := listed(got[3]); list["main"] != string(domain.BoxStopped) {
		t.Errorf("box_list after box_stop main: %v", list)
	}
	l.cancel(t)
}

func TestNamedBoxFifthIsRefusedEvenWithOneStopped(t *testing.T) {
	l := newNamedBoxTask(t)
	desk := l.name("desk")
	wakeBox(t, desk)
	script := ""
	for _, name := range []string{"api", "web", "db"} {
		script += call("box_start", map[string]any{"name": name})
	}
	got := playTools(t, desk, script+call("box_stop", map[string]any{"name": "db"})+call("box_start", map[string]any{"name": "cache"})+
		call("box_list", nil)+held, 6)
	if fifth := got[4]; !fifth.error || strings.Count(fifth.text, "\n") != 4 ||
		!strings.HasPrefix(fifth.text, "moor refused box_start cache\nbox cache: this task already has 4 Boxes") {
		t.Errorf("the fifth start answered %q (error %v), want the four lines of the limit as an error", fifth.text, fifth.error)
	}
	if _, ok := listed(got[5])["cache"]; ok {
		t.Error("box_list shows the refused Box cache")
	}
	l.cancel(t)
}

func TestNamedBoxStopLeavesTheOtherRunning(t *testing.T) {
	l := newNamedBoxTask(t)
	got := playTools(t, l.name("desk"), call("box_start", map[string]any{"name": "api"})+call("box_start", map[string]any{"name": "web"})+
		call("box_stop", map[string]any{"name": "api"})+call("box_list", nil)+
		call("box_exec", map[string]any{"name": "web", "command": "echo still-here"})+call("box_list", nil)+held, 6)
	if list := listed(got[3]); list["api"] != string(domain.BoxStopped) || list["web"] != string(domain.BoxReady) {
		t.Errorf("box_list after box_stop api: %v, want api stopped and web ready", list)
	}
	if !strings.Contains(got[4].text, "still-here") || got[4].error {
		t.Errorf("box_exec web after box_stop api answered %q", got[4].text)
	}
	if list := listed(got[5]); list["api"] != string(domain.BoxStopped) {
		t.Errorf("a command to web started api again: %v", list)
	}
	l.cancel(t)
}

func TestNamedBoxCancelLeavesNothingBehind(t *testing.T) {
	l := newNamedBoxTask(t)
	desk := l.name("desk")
	wakeBox(t, desk)
	got := playTools(t, desk, call("box_start", map[string]any{"name": "api"})+call("box_start", map[string]any{"name": "web"})+
		call("box_list", nil)+held, 3)
	if list := listed(got[2]); len(list) != 3 {
		t.Fatalf("box_list before cancel: %v, want main, api and web", list)
	}
	l.cancel(t)
	for _, kind := range []string{"ps -a", "volume ls", "network ls"} {
		args := append(strings.Fields(kind), "-q", "--filter", "label=moor.product="+l.prefix)
		mirrors := mirrorVolumes(t, l.prefix)
		if ps := slices.DeleteFunc(docker(t, args...), func(s string) bool { return s == "" || slices.Contains(mirrors, s) }); len(ps) > 0 {
			t.Errorf("docker %s by the task's label after cancel: %v", kind, ps)
		}
	}
}
