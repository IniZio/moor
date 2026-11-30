// Command refused is the desk's refused tool: it prints the requests the task's proxies have refused so far, one per
// line, so the agent can name every one on its result page. It runs on the desk, where the task token is, and reads
// only its own task's list.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/cenkalti/backoff/v5"

	"github.com/IniZio/moor/internal/wire"
)

const usage = "usage: refused"

func main() { os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr)) }

// say writes to the terminal, where a failed write has nowhere to be reported.
func say(w io.Writer, format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }

func run(args []string, getenv func(string) string, out, errw io.Writer) int {
	if len(args) != 0 {
		say(errw, "refused: %s\n", usage)
		return 2
	}
	portal, task, token := getenv("MOOR_PORTAL"), getenv("MOOR_TASK"), getenv("MOOR_TASK_TOKEN")
	for name, v := range map[string]string{"MOOR_PORTAL": portal, "MOOR_TASK": task, "MOOR_TASK_TOKEN": token} {
		if v == "" {
			say(errw, "refused: %s is not set: this command runs on a task's desk\n", name)
			return 2
		}
	}
	endpoint := strings.TrimRight(portal, "/") + "/internal/tasks/" + url.PathEscape(task) + "/refused"
	b := backoff.NewExponentialBackOff()
	b.InitialInterval = 500 * time.Millisecond
	ctx := context.Background()
	list, err := backoff.Retry(ctx, func() (wire.RefusedList, error) { return once(ctx, endpoint, token) },
		backoff.WithBackOff(b), backoff.WithMaxTries(5), backoff.WithMaxElapsedTime(30*time.Second))
	if err != nil {
		say(errw, "refused: %v\n", err)
		return 1
	}
	if len(list.Refused) == 0 {
		say(out, "no refused requests so far\n")
		return 0
	}
	for _, r := range list.Refused {
		request := r.Method
		if r.Path != "" {
			request += " " + r.Path
		}
		say(out, "%s:%d\t%s\t%s\t%d\t%s\n", r.Host, r.Port, request, r.Reason, r.Count, r.LastAt.UTC().Format(time.RFC3339))
	}
	return 0
}

// permanent marks an error the tool must not repeat the call for.
func permanent(format string, args ...any) error {
	return backoff.Permanent(fmt.Errorf(format, args...)) //nolint:wrapcheck // Permanent only marks the error it is given
}

func once(ctx context.Context, endpoint, token string) (wire.RefusedList, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return wire.RefusedList{}, permanent("the call: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return wire.RefusedList{}, fmt.Errorf("reach the portal: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	text, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	switch {
	case resp.StatusCode == http.StatusOK:
		var got wire.RefusedList
		if err := json.Unmarshal(text, &got); err != nil {
			return wire.RefusedList{}, permanent("the portal's answer is not a list: %w", err)
		}
		return got, nil
	case resp.StatusCode >= 500:
		return wire.RefusedList{}, fmt.Errorf("the portal answered %d: %s", resp.StatusCode, strings.TrimSpace(string(text[:min(len(text), 512)])))
	}
	return wire.RefusedList{}, permanent("the portal refused the read, %d: %s", resp.StatusCode, strings.TrimSpace(string(text[:min(len(text), 512)])))
}
