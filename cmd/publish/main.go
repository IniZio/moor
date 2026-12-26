// Command publish is the desk's publish tool: the agent runs it with one page, or a folder that holds a page and the
// files it links, one line and optionally a short summary, and the portal makes a new result version of the task. It
// is a plain command, as the portal's task-scope tools also are routes.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/cenkalti/backoff/v5"

	"github.com/IniZio/moor/internal/domain"
)

// maxPage is the portal's cap on a page, which the tool checks first so it does not send what is refused.
const maxPage = 8 << 20

// maxFolderTime is how long a folder's upload may take, which runs as long as its files do.
const maxFolderTime = 30 * time.Minute

const usage = "usage: publish <page.html | folder> --verdict \"one line that says how it went\" [--summary <file.md>] " +
	"[--entry <page in the folder>] [--withdraw <earlier version> --reason \"one line that says why\", once per version] [--name <output>]\n" +
	"A task may publish several outputs: the first is the main one, and each other has its own --name, such as cases or orders.csv. " +
	"A page is one self-contained file: pictures in it must be data URLs. " +
	"A folder below /share holds the page and the files it links, screenshots and recordings, and a person sees them on the result page. " +
	"The page is --entry, else index.html, else index.md, else the one .html or .md file\n" +
	"A Markdown report (publish report.md, or a folder's --entry report.md) is drawn as the result page with a default style: write the result once. " +
	"--summary is a short text shown with the result of an HTML page. A folder's index.html with an index.md beside it and no --summary " +
	"is a page for people, and moor reads the case table from that report"

func main() { os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr)) }

// say writes to the terminal, where a failed write has nowhere to be reported.
func say(w io.Writer, format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }

type job struct {
	file, verdict, entry string
	name                 string
	folder               bool
	summaryFile          string
	portal, task, token  string
	key                  string
	withdraw             []domain.Withdrawal
}

// withdrawFlag adds a version to withdraw, and reasonFlag gives the one added last its reason, so each --withdraw
// takes the --reason after it.
type (
	withdrawFlag struct{ to *[]domain.Withdrawal }
	reasonFlag   struct{ to *[]domain.Withdrawal }
)

func (f withdrawFlag) String() string { return "" }
func (f reasonFlag) String() string   { return "" }

func (f withdrawFlag) Set(s string) error {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return fmt.Errorf("--withdraw takes the number of an earlier version, not %q", s)
	}
	*f.to = append(*f.to, domain.Withdrawal{Version: n})
	return nil
}

// check wants a verdict, and a reason for each version to withdraw.
func (j job) check() error {
	if strings.TrimSpace(j.verdict) == "" {
		return errors.New("--verdict is required: one line that says how it went")
	}
	if j.entry != "" && !j.folder {
		return errors.New("--entry names the page to open in a folder, and " + j.file + " is not one: a file is the page itself")
	}
	if err := domain.CheckOutputName(j.name); err != nil {
		return fmt.Errorf("--name: %w", err)
	}
	for _, w := range j.withdraw {
		if w.Reason == "" {
			return fmt.Errorf("--withdraw %d needs a --reason after it: one line that says why", w.Version)
		}
	}
	return nil
}

func (f reasonFlag) Set(s string) error {
	ws := *f.to
	switch {
	case len(ws) == 0 || ws[len(ws)-1].Reason != "":
		return errors.New("each --reason follows its own --withdraw <version>")
	case strings.TrimSpace(s) == "" || strings.ContainsAny(s, "\r\n"):
		return errors.New("the --reason of a --withdraw is one line that says why")
	}
	ws[len(ws)-1].Reason = strings.TrimSpace(s)
	return nil
}

func run(args []string, getenv func(string) string, out, errw io.Writer) int {
	j, err := parse(args, getenv)
	if err != nil {
		say(errw, "publish: %v\n", err)
		return 2
	}
	call, err := j.call()
	if err != nil {
		say(errw, "publish: %v\n", err)
		return 1
	}
	got, err := j.send(context.Background(), call)
	if err != nil {
		say(errw, "publish: %v\n", err)
		return 1
	}
	if got.Output != "" {
		say(out, "published %s v%d (version %d of the task), the task is %s: %s\n", got.Output, got.Rev, got.Version, got.State, got.URL)
		return 0
	}
	say(out, "published v%d, the task is %s: %s\n", got.Version, got.State, got.URL)
	return 0
}

// call is the request that publishes the page or folder: the page itself, or the path of the folder for the portal to
// read from the desk's share, as the publish tool does. Either way it holds the line and the summary.
func (j job) call() (map[string]any, error) {
	note, err := readSummary(j.summaryFile)
	if err != nil {
		return nil, err
	}
	call := map[string]any{"line": strings.TrimSpace(j.verdict), "summary": note, "key": j.key}
	if len(j.withdraw) > 0 {
		call["withdraw"] = j.withdraw
	}
	if j.name != "" {
		call["name"] = j.name
	}
	if j.folder {
		call["path"] = j.file
		if j.entry != "" {
			call["entry"] = j.entry
		}
		return call, nil
	}
	page, err := os.ReadFile(j.file)
	switch {
	case err != nil:
		return nil, fmt.Errorf("read the page: %w", err)
	case len(page) == 0:
		return nil, fmt.Errorf("%s is empty", j.file)
	case len(page) > maxPage:
		return nil, fmt.Errorf("%s is %d bytes, over the portal's cap of %d", j.file, len(page), maxPage)
	}
	call["page"] = string(page)
	if domain.IsMarkdown(j.file) {
		call["markdown"] = true
		if note == "" {
			return call, checkReport(j.file, page)
		}
	}
	return call, nil
}

// checkReport refuses a report with broken folds before anything is sent. Its size is the page's own limit, already
// checked. The portal checks its case tables against the task's result words.
func checkReport(name string, page []byte) error {
	if _, err := domain.CleanReport(string(page)); errors.Is(err, domain.ErrSummaryFolds) {
		return fmt.Errorf("%s: %w. Nothing was published", name, err)
	}
	return nil
}

// readSummary reads the summary file, which is optional, and refuses one over the cap before anything is sent, since
// a call that sends the page and fails on the summary would not be one atomic publish.
func readSummary(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	b, err := os.ReadFile(path)
	switch {
	case err != nil:
		return "", fmt.Errorf("the summary: %w", err)
	case len(b) > domain.MaxSummaryBytes:
		return "", fmt.Errorf("%s is %d bytes, over the summary cap of %d; shorten it. Nothing was published", path, len(b), domain.MaxSummaryBytes)
	}
	if _, err := domain.CleanSummary(string(b)); errors.Is(err, domain.ErrSummaryFolds) {
		return "", fmt.Errorf("%s: %w. Nothing was published", path, err)
	}
	return string(b), nil
}

// parse reads the page and the verdict in either order, which the flag package alone would not: it stops at the
// first argument that is no flag.
func parse(args []string, getenv func(string) string) (job, error) {
	var j job
	fs := flag.NewFlagSet("publish", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&j.verdict, "verdict", "", "")
	fs.StringVar(&j.summaryFile, "summary", "", "")
	fs.StringVar(&j.entry, "entry", "", "")
	fs.StringVar(&j.name, "name", "", "")
	fs.Var(withdrawFlag{&j.withdraw}, "withdraw", "")
	fs.Var(reasonFlag{&j.withdraw}, "reason", "")
	var files []string
	for rest := args; ; {
		if err := fs.Parse(rest); err != nil {
			return j, fmt.Errorf("%w\n%s", err, usage)
		}
		if fs.NArg() == 0 {
			break
		}
		files, rest = append(files, fs.Arg(0)), fs.Args()[1:]
	}
	if len(files) != 1 {
		return j, errors.New(usage)
	}
	var err error
	if j.file, j.folder, err = folderOf(files[0]); err != nil {
		return j, err
	}
	if err := j.check(); err != nil {
		return j, err
	}
	err = j.readEnv(getenv)
	j.key = rand.Text()
	return j, err
}

// folderOf is the path as the portal reads it, which for a folder is its absolute path, and whether it is a folder.
func folderOf(path string) (string, bool, error) {
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return path, false, nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", false, fmt.Errorf("the folder: %w", err)
	}
	return abs, true, nil
}

// readEnv reads where the portal is and which task this is, as the desk sets them.
func (j *job) readEnv(getenv func(string) string) error {
	j.portal, j.task, j.token = getenv("MOOR_PORTAL"), getenv("MOOR_TASK"), getenv("MOOR_TASK_TOKEN")
	for name, v := range map[string]string{"MOOR_PORTAL": j.portal, "MOOR_TASK": j.task, "MOOR_TASK_TOKEN": j.token} {
		if v == "" {
			return fmt.Errorf("%s is not set: this command runs on a task's desk", name)
		}
	}
	return nil
}

type receipt struct {
	Version int    `json:"version"`
	Output  string `json:"output"`
	Rev     int    `json:"rev"`
	URL     string `json:"url"`
	State   string `json:"state"`
}

// send posts the call and repeats it, under the same key, while the portal or the path to it fails. The key makes a
// repeat of a call that did get through the same version.
func (j job) send(ctx context.Context, call map[string]any) (receipt, error) {
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(call); err != nil {
		return receipt{}, fmt.Errorf("encode the call: %w", err)
	}
	endpoint := strings.TrimRight(j.portal, "/") + "/internal/tasks/" + url.PathEscape(j.task) + "/results"
	b := backoff.NewExponentialBackOff()
	b.InitialInterval = 500 * time.Millisecond
	got, err := backoff.Retry(ctx, func() (receipt, error) { return j.once(ctx, endpoint, body.Bytes()) },
		backoff.WithBackOff(b), backoff.WithMaxTries(5), backoff.WithMaxElapsedTime(time.Minute))
	if err != nil {
		return receipt{}, fmt.Errorf("send the page: %w", err)
	}
	return got, nil
}

// permanent marks an error the tool must not repeat the call for.
func permanent(format string, args ...any) error {
	return backoff.Permanent(fmt.Errorf(format, args...)) //nolint:wrapcheck // Permanent only marks the error it is given
}

// timeout is how long one call may take, which for a folder is the time its files take to upload.
func (j job) timeout() time.Duration {
	if j.folder {
		return maxFolderTime
	}
	return 2 * time.Minute
}

func (j job) once(ctx context.Context, endpoint string, body []byte) (receipt, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return receipt{}, permanent("the call: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+j.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: j.timeout()}).Do(req)
	if err != nil {
		return receipt{}, fmt.Errorf("reach the portal: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	text, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	switch {
	case resp.StatusCode == http.StatusOK:
		var got receipt
		if err := json.Unmarshal(text, &got); err != nil {
			return receipt{}, permanent("the portal's answer is not a receipt: %w", err)
		}
		return got, nil
	case resp.StatusCode >= 500:
		return receipt{}, fmt.Errorf("the portal answered %d: %s", resp.StatusCode, strings.TrimSpace(string(text)))
	}
	return receipt{}, permanent("the portal refused the page, %d: %s", resp.StatusCode, strings.TrimSpace(string(text)))
}
