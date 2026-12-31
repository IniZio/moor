package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

const boxUsage = `       moor box new [NAME] [-sleep-after 2h|never] [-repo OWNER/NAME]   make a Box of your own, named NAME or by moor when left out; it sleeps by itself after that long unused; with -repo it has that repository checked out in /workspace and set up
       moor box sleep NAME   Sleep a Box you made
       moor box start NAME   Start a sleeping Box you made
       moor box rm NAME   delete a Box you made
       moor box spec NAME [-f FILE]   print the lines of a Box you made; with -f, save FILE as its lines over the version just read
       moor box run NAME [-wait] [-access LIST] -repo OWNER/NAME [-harness H] PROMPT   start a task that works in your Box NAME; with -wait, a Box still being made, or one with a task working in it, makes it queue; -access LIST, words separated by commas, is what the task may do on GitHub for this run, such as push,pull_request
       moor box blocked NAME [-json]   one line per request your Box's proxy refused that nobody has decided yet: id, host:port, method, path, how many times
       moor box allow NAME ID   allow the refused request ID of your Box into the Box's own lines`

var errNoRoute = errors.New("no such Box")

// onBox is a verb that acts on one Box by name: the call it makes, what it answers, and the line it prints.
type onBox struct {
	method string
	path   func(name string) string
	done   string
}

var onBoxVerbs = map[string]onBox{
	"rm":    {http.MethodDelete, func(n string) string { return "/api/boxes/" + url.PathEscape(n) }, "Deleted Box %s.\n"},
	"sleep": {http.MethodPost, func(n string) string { return "/api/boxes/" + url.PathEscape(n) + "/sleep" }, "Box %s is asleep.\n"},
	"start": {http.MethodPost, func(n string) string { return "/api/boxes/" + url.PathEscape(n) + "/start" }, "Box %s is running.\n"},
}

// boxWithArgs are the verbs that read their own arguments after the Box's name.
var boxWithArgs = map[string]func(session, context.Context, []string, Env) error{
	"spec":    session.boxSpec,
	"blocked": session.boxBlocked,
	"allow":   session.boxAllow,
}

// box makes, sleeps, starts or deletes a Box the person holds, as the portal's Boxes page does, starts a task in one, or
// lists and allows what its proxy refused.
func box(ctx context.Context, args []string, env Env) error {
	if len(args) == 0 {
		return errors.New("usage:" + strings.TrimPrefix(boxUsage, "      "))
	}
	verb, rest := args[0], args[1:]
	act, acts := onBoxVerbs[verb]
	var name, sleepAfter, repo string
	switch {
	case acts && len(rest) != 1:
		return fmt.Errorf("moor box %s takes the name of one Box\n%s", verb, boxUsage)
	case acts:
		name = rest[0]
	case verb == "run" && len(rest) == 0:
		return errors.New("moor box run takes the name of a Box\n" + boxUsage)
	case verb == "run", boxWithArgs[verb] != nil && len(rest) > 0:
	case verb == "new":
		var err error
		if name, sleepAfter, repo, err = parseNewBox(rest, env); err != nil {
			return err
		}
	default:
		return errors.New("usage:" + strings.TrimPrefix(boxUsage, "      "))
	}
	s, err := env.load()
	if err != nil {
		return err
	}
	switch {
	case acts:
		return s.actOnBox(ctx, act, name, env)
	case verb == "run":
		return s.runInBox(ctx, rest, env)
	case boxWithArgs[verb] != nil:
		return boxWithArgs[verb](s, ctx, rest, env)
	}
	return s.newBox(ctx, name, sleepAfter, repo, env)
}

// parseNewBox reads the name, -sleep-after and -repo in any order, as host add reads its flags.
func parseNewBox(args []string, env Env) (name, sleepAfter, repo string, err error) {
	fs := flag.NewFlagSet("box new", flag.ContinueOnError)
	fs.SetOutput(env.Err)
	fs.StringVar(&sleepAfter, "sleep-after", "", "how long the Box runs unused before it sleeps by itself: 5m to 12h, or never; one hour when left out")
	fs.StringVar(&repo, "repo", "", "the repository to check out in the Box and set up while it is made, OWNER/NAME; left out, the Box starts empty")
	var names []string
	for rest := args; ; rest = fs.Args()[1:] {
		if err := fs.Parse(rest); err != nil {
			return "", "", "", fmt.Errorf("box new: %w", err)
		}
		if fs.NArg() == 0 {
			break
		}
		names = append(names, fs.Arg(0))
	}
	if len(names) > 1 {
		return "", "", "", errors.New("moor box new takes at most one name\n" + boxUsage)
	}
	return strings.Join(names, ""), sleepAfter, repo, nil
}

func (s session) newBox(ctx context.Context, name, sleepAfter, repo string, env Env) error {
	body := map[string]string{"name": name}
	if sleepAfter != "" {
		body["sleep_after"] = sleepAfter
	}
	if repo != "" {
		body["repository"] = repo
	}
	var made listedBox
	err := s.boxCall(ctx, http.MethodPost, "/api/boxes", body, http.StatusCreated, &made)
	if errors.Is(err, errNoRoute) {
		return errors.New("this portal does not make Boxes for people")
	}
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintln(env.Out, made.line())
	return nil
}

// runInBox starts a task in the Box args name, the flags and prompt after the name. A portal that queued the task
// without the Box, as a copy that does not know the field does, is an error, so the person can stop that task.
func (s session) runInBox(ctx context.Context, args []string, env Env) error {
	name := args[0]
	fs := flag.NewFlagSet("box run", flag.ContinueOnError)
	fs.SetOutput(env.Err)
	repo := fs.String("repo", "", "the repository the task works on, OWNER/NAME")
	harness := fs.String("harness", "", "the agent to run; left out, the settings' default")
	wait := fs.Bool("wait", false, "when the Box is still being made or a task already works in it, queue this one rather than be refused")
	access := fs.String("access", "", "what the task may do on GitHub for this run: read, push, pull_request, comment, review, label; left out, what the repository's settings give")
	if err := fs.Parse(args[1:]); err != nil {
		return fmt.Errorf("box run: %w", err)
	}
	if *repo == "" || fs.NArg() == 0 {
		return errors.New("moor box run takes -repo and a prompt\n" + boxUsage)
	}
	body := map[string]any{"repository": *repo, "prompt": strings.Join(fs.Args(), " "), "harness": *harness, "box": name, "wait": *wait}
	fs.Visit(func(f *flag.Flag) {
		if f.Name != "access" {
			return
		}
		body["forge"] = []string{} // given and empty, the API reads none; left out, the field is not sent
		if *access != "" {
			body["forge"] = strings.Split(*access, ",")
		}
	})
	var started struct {
		Task        struct{ ID string }
		Box         string
		WaitsBehind string `json:"waits_behind"`
		WaitsForBox bool   `json:"waits_for_box"`
	}
	err := s.boxCall(ctx, http.MethodPost, "/api/tasks", body, http.StatusCreated, &started)
	switch {
	case errors.Is(err, errNoRoute):
		return fmt.Errorf("You have no Box named %s.", name) //nolint:staticcheck // a sentence the person reads
	case err != nil:
		return err
	case started.Box == "":
		return fmt.Errorf("This portal is being updated and did not start the task in Box %s. It queued task %s as an ordinary task: stop it, or let it run.", name, started.Task.ID) //nolint:staticcheck // a sentence the person reads
	}
	page := strings.TrimSuffix(s.Portal, "/") + "/tasks/" + started.Task.ID
	switch {
	case started.WaitsBehind != "":
		_, _ = fmt.Fprintf(env.Out, "Task %s waits for Box %s, behind task %s: %s\n", started.Task.ID, started.Box, started.WaitsBehind, page)
		return nil
	case started.WaitsForBox:
		_, _ = fmt.Fprintf(env.Out, "Task %s waits for Box %s to be made, then starts: %s\n", started.Task.ID, started.Box, page)
		return nil
	}
	_, _ = fmt.Fprintf(env.Out, "Started task %s in Box %s: %s\n", started.Task.ID, started.Box, page)
	return nil
}

func (s session) actOnBox(ctx context.Context, act onBox, name string, env Env) error {
	err := s.boxCall(ctx, act.method, act.path(name), nil, http.StatusNoContent, nil)
	if errors.Is(err, errNoRoute) {
		return fmt.Errorf("You have no Box named %s.", name) //nolint:staticcheck // a sentence the person reads
	}
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(env.Out, act.done, name)
	return nil
}

// boxCall sends body and reads the answer into out when the portal says want. Any other answer is the sentence the
// portal sent, so a refusal reads as the portal wrote it; a 404 is errNoRoute for the caller to word.
func (s session) boxCall(ctx context.Context, method, path string, body any, want int, out any) error {
	resp, err := s.send(ctx, method, path, "application/json", body, true)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case want:
		if out == nil {
			return nil
		}
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return fmt.Errorf("read the answer: %w", err)
		}
		return nil
	case http.StatusUnauthorized:
		return errSignedOut
	case http.StatusNotFound:
		return errNoRoute
	}
	return sentError(resp)
}

// sentError is the sentence a refusing portal sent, each refused line of a document on its own line.
func sentError(resp *http.Response) error {
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var sent struct {
		Error  string
		Errors []struct {
			Line    int
			Message string
		}
	}
	if json.Unmarshal(msg, &sent) == nil && sent.Error != "" {
		return errors.New(sent.Error)
	}
	if len(sent.Errors) > 0 {
		lines := make([]string, len(sent.Errors))
		for i, p := range sent.Errors {
			lines[i] = fmt.Sprintf("line %d: %s", p.Line, p.Message)
		}
		return errors.New(strings.Join(lines, "\n"))
	}
	if text := strings.TrimSpace(string(msg)); text != "" {
		return errors.New(text)
	}
	return errors.New(resp.Status)
}

// boxSpec prints the lines of the Box args name, or with -f saves a file as its lines over the version it just read, so
// a save over someone's newer one is refused rather than lost.
func (s session) boxSpec(ctx context.Context, args []string, env Env) error {
	name := args[0]
	fs := flag.NewFlagSet("box spec", flag.ContinueOnError)
	fs.SetOutput(env.Err)
	from := fs.String("f", "", "a file to save as the Box's lines")
	if err := fs.Parse(args[1:]); err != nil {
		return fmt.Errorf("box spec: %w", err)
	}
	if fs.NArg() > 0 {
		return errors.New("moor box spec takes the name of one Box\n" + boxUsage)
	}
	path := "/api/boxes/" + url.PathEscape(name) + "/spec"
	var cur struct {
		Text    string
		Version int
	}
	err := s.boxCall(ctx, http.MethodGet, path, nil, http.StatusOK, &cur)
	if errors.Is(err, errNoRoute) {
		return fmt.Errorf("You have no Box named %s.", name) //nolint:staticcheck // a sentence the person reads
	}
	if err != nil {
		return err
	}
	if *from == "" {
		_, _ = fmt.Fprint(env.Out, cur.Text)
		return nil
	}
	text, err := os.ReadFile(*from)
	if err != nil {
		return fmt.Errorf("box spec: %w", err)
	}
	var saved struct{ Version int }
	if err := s.boxCall(ctx, http.MethodPut, path, map[string]any{"base": cur.Version, "text": string(text)}, http.StatusOK, &saved); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(env.Out, "Saved Box %s's lines as v%d.\n", name, saved.Version)
	return nil
}
