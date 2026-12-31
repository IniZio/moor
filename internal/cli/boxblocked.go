package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// blockedRow is a request the Box's proxy refused, as GET /api/boxes/{name}/blocked lists it. Request is the
// request as one line: host or host:port, the method, and the path when there is one.
type blockedRow struct {
	ID       int64
	Request  string
	Count    int
	Decision string
}

// line is the row as one line of the list: id, host:port, method, path, how many times.
func (b blockedRow) line() string {
	parts := strings.SplitN(b.Request, " ", 3)
	for len(parts) < 3 {
		parts = append(parts, "")
	}
	return strings.Join([]string{strconv.FormatInt(b.ID, 10), parts[0], parts[1], parts[2], strconv.Itoa(b.Count)}, "\t")
}

func boxBlockedPath(name string) string {
	return "/api/boxes/" + url.PathEscape(name) + "/blocked"
}

// boxBlocked prints what the proxy of the Box args name refused, one line each, that nobody has decided yet, or the
// API's own JSON with -json.
func (s session) boxBlocked(ctx context.Context, args []string, env Env) error {
	name := args[0]
	fs := flag.NewFlagSet("box blocked", flag.ContinueOnError)
	fs.SetOutput(env.Err)
	asJSON := fs.Bool("json", false, "print the API's list as it sent it")
	if err := fs.Parse(args[1:]); err != nil {
		return fmt.Errorf("box blocked: %w", err)
	}
	if fs.NArg() > 0 {
		return errors.New("moor box blocked takes the name of one Box\n" + boxUsage)
	}
	var raw json.RawMessage
	if err := s.boxCall(ctx, http.MethodGet, boxBlockedPath(name), nil, http.StatusOK, &raw); err != nil {
		return noSuchBox(err, name)
	}
	if *asJSON {
		_, _ = fmt.Fprintln(env.Out, string(raw))
		return nil
	}
	var got struct {
		Blocked []blockedRow `json:"blocked_requests"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		return fmt.Errorf("read the answer: %w", err)
	}
	for _, b := range got.Blocked {
		if b.Decision == "" {
			_, _ = fmt.Fprintln(env.Out, b.line())
		}
	}
	return nil
}

// boxAllow allows request id of the Box args name into the Box's own lines and says which host and, when the API
// answers it, which version of the lines.
func (s session) boxAllow(ctx context.Context, args []string, env Env) error {
	if len(args) != 2 {
		return errors.New("moor box allow takes the name of a Box and the number of a refused request\n" + boxUsage)
	}
	name, id := args[0], args[1]
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		return errors.New("moor box allow takes the name of a Box and the number of a refused request\n" + boxUsage)
	}
	var allowed struct {
		Host    string
		Version int
	}
	path := boxBlockedPath(name) + "/" + url.PathEscape(id)
	err := s.boxCall(ctx, http.MethodPost, path, map[string]string{"action": "allow_box"}, http.StatusOK, &allowed)
	if errors.Is(err, errNoRoute) {
		// The API answers 404 for a Box that is not yours and for a request it does not list; the list tells which.
		if listErr := s.boxCall(ctx, http.MethodGet, boxBlockedPath(name), nil, http.StatusOK, nil); listErr == nil {
			return fmt.Errorf("Box %s has no refused request %s waiting.", name, id) //nolint:staticcheck // a sentence the person reads
		}
	}
	if err != nil {
		return noSuchBox(err, name)
	}
	host := allowed.Host
	if host == "" {
		host = "request " + id
	}
	if allowed.Version > 0 {
		_, _ = fmt.Fprintf(env.Out, "Allowed %s for Box %s. It is in the Box's lines as v%d.\n", host, name, allowed.Version)
		return nil
	}
	_, _ = fmt.Fprintf(env.Out, "Allowed %s for Box %s.\n", host, name)
	return nil
}

// noSuchBox words a 404 as the sentence the other Box commands print; any other error is as it came.
func noSuchBox(err error, name string) error {
	if errors.Is(err, errNoRoute) {
		return fmt.Errorf("You have no Box named %s.", name) //nolint:staticcheck // a sentence the person reads
	}
	return err
}
