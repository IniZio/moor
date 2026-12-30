package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const boxUsage = `       moor box new [NAME]   make a Box of your own, named NAME or by moor when left out
       moor box rm NAME   delete a Box you made`

var errNoRoute = errors.New("no such Box")

// box makes or deletes a Box the person holds, as the portal's Boxes page does.
func box(ctx context.Context, args []string, env Env) error {
	if len(args) == 0 || (args[0] != "new" && args[0] != "rm") {
		return errors.New("usage:" + strings.TrimPrefix(boxUsage, "      "))
	}
	verb, rest := args[0], args[1:]
	switch {
	case verb == "new" && len(rest) > 1:
		return errors.New("moor box new takes at most one name\n" + boxUsage)
	case verb == "rm" && len(rest) != 1:
		return errors.New("moor box rm takes the name of one Box\n" + boxUsage)
	}
	s, err := env.load()
	if err != nil {
		return err
	}
	if verb == "rm" {
		return s.removeBox(ctx, rest[0], env)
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
	switch {
	case resp.StatusCode == want:
		if out == nil {
			return nil
		}
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return fmt.Errorf("read the answer: %w", err)
		}
		return nil
	case resp.StatusCode == http.StatusUnauthorized:
		return errSignedOut
	case resp.StatusCode == http.StatusNotFound:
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
