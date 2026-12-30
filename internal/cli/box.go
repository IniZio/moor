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
	"strings"
)

const boxUsage = `       moor box new [NAME]   make a Box of your own, named NAME or by moor when left out
       moor box rm NAME   delete a Box you made
       moor box run NAME -repo OWNER/NAME [-harness H] PROMPT   start a task that works in your Box NAME`

var errNoRoute = errors.New("no such Box")

// box makes or deletes a Box the person holds, as the portal's Boxes page does.
func box(ctx context.Context, args []string, env Env) error {
	if len(args) == 0 || (args[0] != "new" && args[0] != "rm" && args[0] != "run") {
		return errors.New("usage:" + strings.TrimPrefix(boxUsage, "      "))
	}
	verb, rest := args[0], args[1:]
	switch {
	case verb == "new" && len(rest) > 1:
		return errors.New("moor box new takes at most one name\n" + boxUsage)
	case verb == "rm" && len(rest) != 1:
		return errors.New("moor box rm takes the name of one Box\n" + boxUsage)
	case verb == "run" && len(rest) == 0:
		return errors.New("moor box run takes the name of a Box\n" + boxUsage)
	}
	s, err := env.load()
	if err != nil {
		return err
	}
	switch verb {
	case "rm":
		return s.removeBox(ctx, rest[0], env)
	case "run":
		return s.runInBox(ctx, rest, env)
	}
	return s.newBox(ctx, strings.Join(rest, ""), env)
}

func (s session) newBox(ctx context.Context, name string, env Env) error {
	var made listedBox
	err := s.boxCall(ctx, http.MethodPost, "/api/boxes", map[string]string{"name": name}, http.StatusCreated, &made)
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
	if err := fs.Parse(args[1:]); err != nil {
		return fmt.Errorf("box run: %w", err)
	}
	if *repo == "" || fs.NArg() == 0 {
		return errors.New("moor box run takes -repo and a prompt\n" + boxUsage)
	}
	body := map[string]string{"repository": *repo, "prompt": strings.Join(fs.Args(), " "), "harness": *harness, "box": name}
	var started struct {
		Task struct{ ID string }
		Box  string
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
	_, _ = fmt.Fprintf(env.Out, "Started task %s in Box %s: %s/tasks/%s\n", started.Task.ID, started.Box, strings.TrimSuffix(s.Portal, "/"), started.Task.ID)
	return nil
}

func (s session) removeBox(ctx context.Context, name string, env Env) error {
	err := s.boxCall(ctx, http.MethodDelete, "/api/boxes/"+url.PathEscape(name), nil, http.StatusNoContent, nil)
	if errors.Is(err, errNoRoute) {
		return fmt.Errorf("You have no Box named %s.", name) //nolint:staticcheck // a sentence the person reads
	}
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(env.Out, "Deleted Box %s.\n", name)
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
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
	var sent struct{ Error string }
	if json.Unmarshal(msg, &sent) == nil && sent.Error != "" {
		return errors.New(sent.Error)
	}
	if text := strings.TrimSpace(string(msg)); text != "" {
		return errors.New(text)
	}
	return errors.New(resp.Status)
}
