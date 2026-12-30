package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"strings"
)

const boxesUsage = "usage: moor boxes [-json]   one line per Box you may see: name, state, host, task, owner"

// boxes lists the Boxes the portal says the person may see, as a line each, or as the portal's own JSON.
func boxes(ctx context.Context, args []string, env Env) error {
	fs := flag.NewFlagSet("boxes", flag.ContinueOnError)
	fs.SetOutput(env.Err)
	asJSON := fs.Bool("json", false, "print the portal's list as it sent it")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("boxes: %w", err)
	}
	if fs.NArg() != 0 {
		return errors.New("moor boxes takes no argument\n" + boxesUsage)
	}
	s, err := env.load()
	if err != nil {
		return err
	}
	var got struct {
		Boxes []listedBox `json:"boxes"`
	}
	if *asJSON {
		var raw json.RawMessage
		if err := s.fetch(ctx, http.MethodGet, "/api/boxes", nil, &raw); err != nil {
			return fmt.Errorf("list the Boxes: %w", err)
		}
		_, _ = fmt.Fprintln(env.Out, string(raw))
		return nil
	}
	if err := s.fetch(ctx, http.MethodGet, "/api/boxes", nil, &got); err != nil {
		return fmt.Errorf("list the Boxes: %w", err)
	}
	for _, b := range got.Boxes {
		_, _ = fmt.Fprintln(env.Out, b.line())
	}
	return nil
}

// listedBox is a Box as GET /api/boxes lists it. A portal before held Boxes sends no owner, only who started its task.
type listedBox struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Host  string `json:"host"`
	Title string `json:"title"`
	Owner string `json:"owner"`
	By    string `json:"started_by"`
	Login string `json:"started_by_login"`
}

// line is the Box as one line of the list: name, state, host, task, owner.
func (b listedBox) line() string {
	return strings.Join([]string{b.Name, b.State, b.Host, b.Title, b.owner()}, "\t")
}

func (b listedBox) owner() string {
	for _, o := range []string{b.Login, b.Owner, b.By} {
		if o != "" {
			return o
		}
	}
	return ""
}
