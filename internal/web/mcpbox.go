package web

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

type startArgs struct {
	Name  string `json:"name" jsonschema:"the Box's name, a lower-case letter then up to 19 of a-z, 0-9 and -"`
	Fresh bool   `json:"fresh,omitempty" jsonschema:"make a Box never made from the Box image alone, with no warm state and no setup"`
}

type portArgs struct {
	Name string `json:"name" jsonschema:"the Box's name"`
	Port int    `json:"port" jsonschema:"the port a process in the Box listens on, 1 to 65535"`
}

type boxArgs struct {
	Name string `json:"name" jsonschema:"the Box's name, a lower-case letter then up to 19 of a-z, 0-9 and -"`
}

// addBoxTools are the task's Box verbs. Each answers with the routes' own functions, so a tool and the desk's box
// command meet the same rules.
func (t taskScope) addBoxTools(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "box_list", Description: "List this task's Boxes, one per line: name and state."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			if why, err := s.boxRefusal(ctx, t.task); why != "" || err != nil {
				return toolRefusal(why), nil, err
			}
			boxes, err := s.deps.Boxes.BoxesOf(ctx, t.task)
			if err != nil {
				return nil, nil, fmt.Errorf("list the Boxes: %w", err)
			}
			return toolText(boxLines(boxes)), nil, nil
		})
	mcp.AddTool(m, &mcp.Tool{Name: "box_stop", Description: "Stop one of this task's Boxes. It keeps its files; box_start starts it again."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in boxArgs) (*mcp.CallToolResult, any, error) {
			name, why, err := s.liveBox(ctx, t.task, in.Name)
			if why != "" || err != nil {
				return toolRefusal(why), nil, err
			}
			if _, why, cut := s.atLink(ctx, t.task, boxAsk{method: http.MethodDelete, name: name, here: s.stopHere}); why != "" {
				return toolRefusal(cutLine(why, cut, "box_stop it again\n")), nil, nil
			}
			return toolText(string(name) + " stopped\n"), nil, nil
		})
	t.addStart(s, m)
	t.addPort(s, m)
	s.addExecTools(m, t.execTarget(s), execDescriptions{
		"Run a command in one of this task's running Boxes and wait up to wait_seconds for it to end. " +
			"A command still running then runs on: the answer gives its exec id for box_exec_wait and box_exec_kill.",
		"Wait again up to wait_seconds for an exec box_exec started to end, and show its output past after_bytes.",
		"Stop an exec box_exec started, with every process it started, and show how it ended.",
	})
}

func (t taskScope) addPort(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "box_port", Description: "Give the address of a port of one of this task's Boxes, which every Box of the task reaches."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in portArgs) (*mcp.CallToolResult, any, error) {
			name, why, err := s.liveBox(ctx, t.task, in.Name)
			if why != "" || err != nil {
				return toolRefusal(why), nil, err
			}
			if in.Port < 1 || in.Port > 65535 {
				return toolRefusal(fmt.Sprintf("%d is not a port: give 1 to 65535\n", in.Port)), nil, nil
			}
			if _, why, err := s.madeBox(ctx, t.task, name); why != "" || err != nil {
				return toolRefusal(why), nil, err
			}
			// The name is the Box's address on the task's network, which Docker's DNS answers for every Box.
			return toolText(fmt.Sprintf("http://%s:%d\nreachable from every Box of this task. "+
				"A person cannot open it: take a screenshot in a Box and publish it. "+
				"A person watches the Box's screen on the task's Screen tab.\n", name, in.Port)), nil, nil
		})
}

func (t taskScope) addStart(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "box_start", Description: "Start one of this task's Boxes, making it when the task has none by that name, " +
		"and wait until it is set up. A setup that runs longer than 4 minutes goes on after the answer says so: call box_start " +
		"with the same name again to wait for it, and the answer says whether the setup worked and how long it took, or " +
		"why it failed. A task has at most 4 Boxes, stopped ones included."},
		func(ctx context.Context, req *mcp.CallToolRequest, in startArgs) (*mcp.CallToolResult, any, error) {
			name, why, err := s.liveBox(ctx, t.task, in.Name)
			if why != "" || err != nil {
				return toolRefusal(why), nil, err
			}
			began := time.Now()
			body, why, goesOn := s.startAtLink(ctx, req, t.task, name, in.Fresh)
			if goesOn {
				return toolText(s.goesOnText(ctx, t.task, name)), nil, nil
			}
			var got wire.BoxAnswer
			if why == "" {
				if got, err = s.startAnswer(ctx, t.task, name, body); err != nil {
					return nil, nil, err
				}
			}
			return startText(name, got, why, time.Since(began), s.bareBox(ctx, t.task)), nil, nil
		})
}

// goesOnText is what a box_start that ended before its start did says: what the Box waits for, or that its setup goes on.
func (s *server) goesOnText(ctx context.Context, id domain.TaskID, name domain.BoxName) string {
	again := fmt.Sprintf(" Call box_start with the name %s again to wait for it.\n", name)
	if t, err := s.deps.Tasks.Load(ctx, id); err == nil {
		if v := s.slotAskWait(ctx, t); v != nil {
			return string(name) + " has not started yet. " + v.Line() + again
		}
	}
	return stillStarting(name, s.setupTold(ctx, id, name))
}

// startAtLink asks for the start of Box name and gives the answer, or why there is none. goesOn is true when the call
// ended first: a desk gives up on a call it hears nothing of for 5 minutes, and a hop on the way may hold the progress
// back. The start runs on without a caller, and the next box_start waits for it.
func (s *server) startAtLink(ctx context.Context, req *mcp.CallToolRequest, id domain.TaskID, name domain.BoxName, fresh bool) ([]byte, string, bool) {
	query, reason := "", "box_start "+string(name)
	if fresh {
		query, reason = "fresh=1", reason+" --fresh"
	}
	ask, _ := json.Marshal(map[string]string{"Reason": reason})
	timed, stopTimer := context.WithTimeout(ctx, cmp.Or(s.cfg.BoxWait, 4*time.Minute))
	defer stopTimer()
	waited, stop := s.untilStopping(timed)
	defer stop()
	var body []byte
	var why string
	tellWhile(ctx, req, cmp.Or(s.cfg.BoxProgress, 15*time.Second), "Box "+string(name)+" starting", func() {
		var cut bool
		body, why, cut = s.atLink(waited, id, boxAsk{method: http.MethodPost, name: name, query: query, body: ask, here: s.startHere})
		why = cutLine(why, cut, fmt.Sprintf("A start under way goes on. Call box_start with the name %s again to wait for it.\n", name))
	})
	goesOn := why != "" && (waited.Err() != nil || s.stopping()) && ctx.Err() == nil
	return body, why, goesOn
}

func (s *server) startAnswer(ctx context.Context, id domain.TaskID, name domain.BoxName, body []byte) (wire.BoxAnswer, error) {
	var got wire.BoxAnswer
	if err := json.Unmarshal(body, &got); err != nil {
		return got, fmt.Errorf("read the Box start: %w", err)
	}
	if got.Box == wire.BoxRunning && got.Setup == nil {
		got.Setup = s.setupTold(ctx, id, name)
	}
	return got, nil
}

// setupTold is how the setup of the last start of Box name went as the task's rows tell it, nil when they do not. The link
// that ran a start forgets it when the host links again, as on a deploy, and its rows stay.
func (s *server) setupTold(ctx context.Context, id domain.TaskID, name domain.BoxName) *wire.BoxSetup {
	rows, err := s.eventsAfter(ctx, id, 0)
	if err != nil {
		slog.Warn("how a setup went was not read", "task", id, "box", name, "err", err)
		return nil
	}
	return setupIn(rows, name)
}

func stillStarting(name domain.BoxName, setup *wire.BoxSetup) string {
	stands := "its setup goes on"
	if setup != nil && setup.Failed == "" {
		stands = fmt.Sprintf("its setup worked, it took %s, and moor still readies the Box", setup.Took.Round(time.Second))
	}
	return fmt.Sprintf("%s is still starting: %s. Call box_start with the name %s again to wait for it.\n", name, stands, name)
}

// setupIn reads a note as of the Box whose start came last, as the task page does.
func setupIn(rows []domain.EventRow, name domain.BoxName) *wire.BoxSetup {
	var got *wire.BoxSetup
	var began time.Time
	mine := false
	for _, r := range rows {
		if of, ok := startingBox(r); ok {
			if mine = of == name; mine {
				got, began = nil, r.At
			}
			continue
		}
		switch phase, detail := phaseOf(r); {
		case !mine:
		case phase == domain.PhaseBox:
			began = r.At
		case phase == domain.PhaseSetup:
			got = &wire.BoxSetup{Took: r.At.Sub(began)}
		case phase == domain.PhaseSetupFailed:
			got = &wire.BoxSetup{Took: r.At.Sub(began), Failed: detail}
		}
	}
	return got
}

func startingBox(r domain.EventRow) (domain.BoxName, bool) {
	var d domain.BoxData
	if r.Kind != domain.KindBox || json.Unmarshal(r.Data, &d) != nil || d.State != domain.BoxStarting {
		return "", false
	}
	name, err := domain.ParseBoxName(d.Name)
	return name, err == nil
}

func phaseOf(r domain.EventRow) (phase, detail string) {
	var d domain.NoteData
	if r.Kind != domain.KindNote || json.Unmarshal(r.Data, &d) != nil {
		return "", ""
	}
	return domain.NotePhase(d.Text)
}

// bareBox tells whether the task's Boxes hold no checkout of a repository, false when the task does not read.
func (s *server) bareBox(ctx context.Context, id domain.TaskID) bool {
	t, err := s.deps.Tasks.Load(ctx, id)
	return err == nil && t.BoxHoldsNoRepo()
}

// noCheckout is what a Box start adds for a Box that holds no checkout of a repository.
const noCheckout = "It holds no checkout of a repository."

// startText is what a start of Box name came to, as the agent reads it: a start that failed, or whose setup failed,
// is an error. A Box that holds no checkout of a repository says so.
func startText(name domain.BoxName, got wire.BoxAnswer, why string, took time.Duration, bare bool) *mcp.CallToolResult {
	tree := cmp.Or(got.Tree, domain.Workspace)
	if bare {
		tree += "\n" + noCheckout
	}
	switch {
	case why != "":
		return toolRefusal(why)
	case got.Box == wire.BoxFailed:
		return toolRefusal(strings.TrimSuffix(got.Reason, "\n") + "\n")
	case got.SetupFailed != "":
		return toolRefusal(fmt.Sprintf("%s started but its setup failed, its last lines:\n%s\n", name, strings.TrimRight(got.SetupFailed, "\n")))
	case got.Setup != nil && got.Setup.Failed != "":
		return toolRefusal(fmt.Sprintf("%s runs, but its setup failed, its last lines:\n%s\n", name, strings.TrimRight(got.Setup.Failed, "\n")))
	case got.StateFailed != "":
		return toolRefusal(fmt.Sprintf("%s runs, but later tasks cannot start from its state:\n%s\n", name, strings.TrimRight(got.StateFailed, "\n")))
	case got.Box == wire.BoxRunning:
		return toolText(fmt.Sprintf("%s already running, %s\n", name, tree) + setupText(got.Setup))
	}
	text := fmt.Sprintf("%s ready in %.1fs, %s\n", name, took.Seconds(), tree) + setupText(got.Setup)
	if got.Restarted {
		text += "Box restarted, earlier processes are gone\n"
	}
	if got.PutBack != "" {
		text += got.PutBack + "\n"
	}
	return toolText(text)
}

// setupText says a setup that worked took as long as it did, for the call that finds the Box up after the start that
// ran it ended: that start may have ended while no call of the desk waited.
func setupText(s *wire.BoxSetup) string {
	if s == nil {
		return ""
	}
	return fmt.Sprintf("Its setup worked, it took %s.\n", s.Took.Round(time.Second))
}

// untilStopping is ctx, which also ends once this replica begins to stop, so a call that waits answers while its
// connection still stands.
func (s *server) untilStopping(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		select {
		case <-s.cfg.Stopping:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

// stopping tells whether this replica began to stop, which a context of untilStopping shows only a moment later.
func (s *server) stopping() bool {
	select {
	case <-s.cfg.Stopping:
		return true
	default:
		return false
	}
}

// tellWhile runs work, and while it runs tells a desk that asked for progress every so often that it still waits: a
// client gives up on a call it hears nothing of.
func tellWhile(ctx context.Context, req *mcp.CallToolRequest, every time.Duration, what string, work func()) {
	token := req.Params.GetProgressToken()
	if token == nil {
		work()
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		work()
	}()
	tick := time.NewTicker(every)
	defer tick.Stop()
	began := time.Now()
	logged := false
	for n := 1; ; n++ {
		select {
		case <-done:
			return
		case <-tick.C:
			err := req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{
				ProgressToken: token, Progress: float64(n), Message: fmt.Sprintf("%s, %ds", what, int(time.Since(began).Seconds())),
			})
			if err != nil && !logged {
				logged = true
				slog.Warn("a progress notification was not sent", "what", what, "err", err)
			}
		}
	}
}

func boxLines(boxes []domain.NamedBox) string {
	if len(boxes) == 0 {
		return "this task has no Box yet\n"
	}
	var b strings.Builder
	for _, x := range boxes {
		fmt.Fprintf(&b, "%s %s\n", x.Name, x.State)
	}
	return b.String()
}

// boxRefusal is why the task's Boxes take no call, in the words its terminal uses, and empty while it has a session.
func (s *server) boxRefusal(ctx context.Context, id domain.TaskID) (string, error) {
	_, why, err := s.runningTask(ctx, id)
	return why, err
}

// runningTask is the task, and why a call of it is refused, empty while it runs.
func (s *server) runningTask(ctx context.Context, id domain.TaskID) (domain.Task, string, error) {
	t, err := s.deps.Tasks.Load(ctx, id)
	if err != nil {
		return t, "", fmt.Errorf("read task %s: %w", id, err)
	}
	if t.WaitsForStarted() {
		return t, startsWaitRefusal, nil
	}
	if t.State.HasSession() {
		return t, "", nil
	}
	_, why := s.termProblem(ctx, id, fmt.Errorf("the task is %s: %w", t.State, domain.ErrNoSession))
	return t, why, nil
}

// liveBox reads the name the agent gave, and why the call is refused when its task does not run or the name is bad.
func (s *server) liveBox(ctx context.Context, id domain.TaskID, raw string) (domain.BoxName, string, error) {
	if why, err := s.boxRefusal(ctx, id); why != "" || err != nil {
		return "", why, err
	}
	name, err := domain.ParseBoxName(raw)
	if err != nil {
		return "", err.Error(), nil
	}
	return name, "", nil
}

// madeBox is the task's Box name, and why the call is refused when the task never made it.
func (s *server) madeBox(ctx context.Context, id domain.TaskID, name domain.BoxName) (domain.NamedBox, string, error) {
	boxes, err := s.deps.Boxes.BoxesOf(ctx, id)
	if err != nil {
		return domain.NamedBox{}, "", fmt.Errorf("list the Boxes: %w", err)
	}
	i := slices.IndexFunc(boxes, func(b domain.NamedBox) bool { return b.Name == name })
	if i < 0 {
		return domain.NamedBox{}, "this task has no Box " + string(name) + "; box_start it\n", nil
	}
	return boxes[i], "", nil
}

// cutLine is why a call came to no outcome, followed by next when the Box route cut it short.
func cutLine(why string, cut bool, next string) string {
	if !cut {
		return why
	}
	return strings.TrimSuffix(why, "\n") + "\n" + next
}

// boxAsk is one ask of a Box route: its method, the Box and the path under it, the query and body, and the handler
// that answers it. once is an ask that must not run twice, such as the start of a command.
type boxAsk struct {
	method string
	name   domain.BoxName
	sub    string
	path   string
	query  string
	body   []byte
	once   bool
	here   func(http.ResponseWriter, *http.Request, domain.TaskID)
}

// atLink asks a Box route's handler where the task's link is, as the desk's own ask goes, waiting out a runner that
// redials and hopping to the replica that holds the link. It gives the answer's body, or why there is none and whether
// the ask was cut short, in which case why ends before the box command's advice. A once ask that never ran is not cut.
func (s *server) atLink(ctx context.Context, id domain.TaskID, a boxAsk) ([]byte, string, bool) {
	body, why, cut, _ := s.atLinkCode(ctx, id, a)
	return body, why, cut
}

// atLinkCode is atLink with the status the route answered, which tells a replica that has no such route.
func (s *server) atLinkCode(ctx context.Context, id domain.TaskID, a boxAsk) ([]byte, string, bool, int) {
	a.path = cmp.Or(a.path, "/internal/box/"+string(id)+"/"+string(a.name)+a.sub)
	r := httptest.NewRequestWithContext(ctx, a.method, a.path+"?"+a.query, nil)
	r.ContentLength = int64(len(a.body))
	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", string(id))
	rc.URLParams.Add("name", string(a.name))
	r = r.WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc))
	w := httptest.NewRecorder()
	s.awaitLink(w, r, id, a)
	if w.Code >= 200 && w.Code < 300 {
		return w.Body.Bytes(), "", false, w.Code
	}
	cut := w.Code == http.StatusServiceUnavailable && (!a.once || w.Header().Get(relinkHeader) == "")
	var e struct{ Error string }
	if json.Unmarshal(w.Body.Bytes(), &e) == nil && e.Error != "" {
		return nil, strings.TrimSuffix(e.Error, askAgain), cut, w.Code
	}
	return nil, strings.TrimSpace(string(bytes.TrimSpace(w.Body.Bytes()))), cut, w.Code
}
