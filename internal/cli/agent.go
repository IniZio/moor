package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"
)

const agentUsage = `usage: moor ask [TASK [ASK ANSWER...]]   what is for you, a task's asks, or an answer to one
       moor try SPEC -home REF [-base REF] [-case NAME]... [-runs N]   start a Try of the home at REF
       moor compare TRYID | moor compare -experiment NAME   the table of a Try or an experiment
       moor listen [TASK]   one line per event of the task list, or of one task, until interrupted`

// fetch sends body as JSON and reads a JSON answer into out. Any status but want is an error that carries the portal's
// own words, so a refusal reads as the portal wrote it.
func (s session) fetch(ctx context.Context, method, path string, body, out any, want ...int) error {
	resp, err := s.send(ctx, method, path, "application/json", body, true)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		return errSignedOut
	}
	if !contains(want, resp.StatusCode) {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return fmt.Errorf("read the answer: %w", err)
		}
	}
	return nil
}

func contains(want []int, code int) bool {
	if len(want) == 0 {
		return code == http.StatusOK
	}
	for _, w := range want {
		if w == code {
			return true
		}
	}
	return false
}

func table(out io.Writer, rows ...[]string) {
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	for _, r := range rows {
		_, _ = fmt.Fprintln(w, strings.Join(r, "\t"))
	}
	_ = w.Flush()
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func ask(ctx context.Context, args []string, env Env) error {
	s, err := env.load()
	if err != nil {
		return err
	}
	switch {
	case len(args) == 0:
		return forMe(ctx, s, env)
	case len(args) == 1:
		return asksOf(ctx, s, args[0], env)
	case len(args) >= 3:
		path := "/api/tasks/" + url.PathEscape(args[0]) + "/asks/" + url.PathEscape(args[1]) + "/answer"
		if err := s.fetch(ctx, http.MethodPost, path, map[string]string{"answer": strings.Join(args[2:], " ")}, nil); err != nil {
			return fmt.Errorf("answer ask %s of #%s: %w", args[1], args[0], err)
		}
		_, _ = fmt.Fprintf(env.Out, "answered ask %s of #%s\n", args[1], args[0])
		return nil
	}
	return errors.New("moor ask takes a task and an ask number and the answer, or a task, or nothing\n" + agentUsage)
}

func forMe(ctx context.Context, s session, env Env) error {
	var list struct {
		Tasks []struct{ ID, Title, State, Why string }
	}
	if err := s.fetch(ctx, http.MethodGet, "/api/tasks?for=you", nil, &list); err != nil {
		return fmt.Errorf("list what is for you: %w", err)
	}
	rows := [][]string{{"TASK", "STATE", "WHY", "TITLE"}}
	for _, t := range list.Tasks {
		rows = append(rows, []string{"#" + t.ID, t.State, t.Why, t.Title})
	}
	table(env.Out, rows...)
	return nil
}

func asksOf(ctx context.Context, s session, id string, env Env) error {
	var list struct{ Asks []askRow }
	if err := s.fetch(ctx, http.MethodGet, "/api/tasks/"+url.PathEscape(id)+"/asks", nil, &list); err != nil {
		return fmt.Errorf("list the asks of #%s: %w", id, err)
	}
	rows := [][]string{{"ASK", "KIND", "STATUS", "TEXT", "OPTIONS OR ANSWER"}}
	for _, a := range list.Asks {
		rows = append(rows, a.row())
	}
	table(env.Out, rows...)
	return nil
}

type askRow struct {
	ID         int64
	Kind, Text string
	Options    []string
	Answered   bool
	Answer     string
	Superseded bool
}

func (a askRow) row() []string {
	status, extra := "open", strings.Join(a.Options, " | ")
	switch {
	case a.Answered:
		status, extra = "answered", a.Answer
	case a.Superseded:
		status = "superseded"
	}
	return []string{strconv.FormatInt(a.ID, 10), a.Kind, status, strings.ReplaceAll(a.Text, "\n", " "), dash(extra)}
}

type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error { *l = append(*l, v); return nil }

func try(ctx context.Context, args []string, env Env) error {
	var spec string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		spec, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("try", flag.ContinueOnError)
	fs.SetOutput(env.Err)
	home := fs.String("home", "", "the ref of the home to try")
	base := fs.String("base", "", "the ref to compare against, the home's default branch when left out")
	runs := fs.Int("runs", 1, "runs of each case per arm")
	var cases listFlag
	fs.Var(&cases, "case", "a case to run, repeatable, every case of the spec when left out")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("try: %w", err)
	}
	if spec == "" && fs.NArg() == 1 {
		spec = fs.Arg(0)
	}
	if spec == "" || *home == "" {
		return errors.New("moor try takes a spec and -home REF\n" + agentUsage)
	}
	s, err := env.load()
	if err != nil {
		return err
	}
	body := map[string]any{"spec": spec, "cases": cases, "home_ref": *home, "base_ref": *base, "runs": *runs}
	var got struct {
		ID     int64
		URL    string
		Failed string
	}
	if err := s.fetch(ctx, http.MethodPost, "/api/tries", body, &got, http.StatusCreated); err != nil {
		return fmt.Errorf("start the Try: %w", err)
	}
	_, _ = fmt.Fprintf(env.Out, "try %d %s%s\n", got.ID, s.Portal, got.URL)
	if got.Failed != "" {
		_, _ = fmt.Fprintln(env.Out, "failed:", got.Failed)
	}
	return nil
}

func compare(ctx context.Context, args []string, env Env) error {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	fs.SetOutput(env.Err)
	experiment := fs.String("experiment", "", "compare the tasks of this settings experiment")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("compare: %w", err)
	}
	if (*experiment == "") == (fs.NArg() != 1) {
		return errors.New("moor compare takes a Try id, or -experiment NAME\n" + agentUsage)
	}
	s, err := env.load()
	if err != nil {
		return err
	}
	path := "/api/tries/" + url.PathEscape(fs.Arg(0))
	if *experiment != "" {
		path = "/api/experiments/" + url.PathEscape(*experiment)
	}
	var got struct {
		Delta string
		Rows  []struct {
			Case, Arm, Task, Verdict string
			Steps                    *int
			Tokens                   *int64
			Minutes                  *float64
			Asks, Refusals           int
		}
	}
	if err := s.fetch(ctx, http.MethodGet, path, nil, &got); err != nil {
		return fmt.Errorf("compare: %w", err)
	}
	rows := [][]string{{"CASE", "ARM", "TASK", "VERDICT", "STEPS", "TOKENS", "MIN", "ASKS", "REFUSALS"}}
	for _, r := range got.Rows {
		rows = append(rows, []string{dash(r.Case), r.Arm, "#" + r.Task, dash(r.Verdict), num(r.Steps), num(r.Tokens), minutes(r.Minutes), strconv.Itoa(r.Asks), strconv.Itoa(r.Refusals)})
	}
	table(env.Out, rows...)
	if got.Delta != "" {
		_, _ = fmt.Fprintln(env.Out, got.Delta)
	}
	return nil
}

func num[T int | int64](n *T) string {
	if n == nil {
		return "-"
	}
	return fmt.Sprint(*n)
}

func minutes(m *float64) string {
	if m == nil {
		return "-"
	}
	return strconv.FormatFloat(*m, 'f', 1, 64)
}

// listen prints one line per event, the event's name then its data, of the task list or of one task.
func listen(ctx context.Context, args []string, env Env) error {
	if len(args) > 1 {
		return errors.New("moor listen takes a task, or nothing\n" + agentUsage)
	}
	s, err := env.load()
	if err != nil {
		return err
	}
	path := "/api/tasks/events"
	if len(args) == 1 {
		path = "/api/tasks/" + url.PathEscape(args[0]) + "/events"
	}
	resp, err := s.send(ctx, http.MethodGet, path, "text/event-stream", nil, false)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		return errSignedOut
	}
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return fmt.Errorf("listen: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	return printNamed(ctx, resp.Body, env.Out)
}

// printNamed prints each event as its name then its data, until the stream or the run ends.
func printNamed(ctx context.Context, r io.Reader, out io.Writer) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	name := "message"
	for sc.Scan() {
		line := sc.Text()
		if v, ok := strings.CutPrefix(line, "event:"); ok {
			name = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(line, "data:"); ok {
			_, _ = fmt.Fprintln(out, name, strings.TrimPrefix(v, " "))
		}
	}
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		return fmt.Errorf("read the events: %w", err)
	}
	return nil
}
