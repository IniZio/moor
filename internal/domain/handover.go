package domain

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// MaxHandover is the most bytes Handover writes when it can drop something to get there. It never drops a person's
// message or an output line, which it shortens instead, so a task with hundreds of them may run past it.
const MaxHandover = 32 << 10

// MaxHandoverHard is the most bytes Handover ever writes. The runner hands the summary to the desk in one environment
// variable, which Linux caps at 128 KiB, so past this the oldest events are dropped whole.
const MaxHandoverHard = 96 << 10

const (
	// maxMessage is how many characters of one person's message the summary keeps whole, and maxBrief how many of the
	// message, answer or line it keeps when the cap squeezes it.
	maxMessage = 1500
	maxBrief   = 160
	maxLine    = 300
	// tailRoom is what the closing lines may take beyond the cap's share of the entries.
	tailRoom   = 400
	handoverAt = "2006-01-02 15:04 UTC"
)

// entry is one thing the summary tells: full as it reads when it fits, short as it reads squeezed, empty for one the cap
// may only drop. An ask is what the cap drops first, the oldest first.
type entry struct {
	at          time.Time
	full, short string
	ask         bool
}

// ended is how the run before a reopen ended, held until the reopen's own row says the run is over for good.
type ended struct {
	at         time.Time
	to, reason string
}

// story is the summary being read out of a task's rows. entries run in the order of the rows' times.
type story struct {
	task    TaskID
	prompt  string
	entries []entry
	// asks and urls say where an ask and an output already told sit in entries, so a later row of it changes that one.
	asks map[int64]int
	urls map[string]int
	// held are the lines the coming start types after its own line, which the summary leaves out; typed counts each text a
	// person typed here, so the log's copy of it is not told twice.
	held  map[string]bool
	out   map[string]bool
	typed map[string]int
	runs  int
	end   *ended
	made  bool
}

// Handover is the written summary a task reopened after its containers were removed gives its new agent: the first
// prompt, each message a person sent, each question the agent asked with its answer, each output it published and each
// pull request or branch it pushed, and how each earlier run ended, oldest first, as markdown. It is made from the
// task's rows alone: no word of the agent's own, no tool call and no file. It is cut to MaxHandover by dropping the
// oldest questions first, then shortening the oldest messages and outputs, and its last line says what was left out.
func Handover(prompt string, rows []EventRow) string {
	s := &story{prompt: prompt, asks: map[int64]int{}, urls: map[string]int{}, held: map[string]bool{}, typed: map[string]int{}}
	if len(rows) > 0 {
		s.task = rows[0].Task
	}
	s.prepare(rows)
	for _, r := range rows {
		if read, ok := readers[r.Kind]; ok {
			read(s, r)
		}
	}
	s.flush()
	return s.text()
}

// readers say how each kind of row that tells something adds to the story. The rest, such as the agent's tool calls, its
// plan and its own lines, tell nothing.
var readers = map[EventKind]func(*story, EventRow){
	KindMessage:   (*story).message,
	KindAsk:       (*story).askRow,
	KindPublished: (*story).published,
	KindOutput:    (*story).output,
	KindState:     (*story).state,
}

// prepare reads what the rows say of every line before it is told: the lines the coming start types, and the texts typed.
func (s *story) prepare(rows []EventRow) {
	s.out = LinesOut(rows)
	for _, l := range HeldLines(rows) {
		if l.Waits == HeldStart {
			s.held[l.ID] = true
		}
	}
	for _, r := range rows {
		var d MessageData
		if r.Kind == KindMessage && json.Unmarshal(r.Data, &d) == nil && d.Role == RolePerson && d.Source != SourceTranscript {
			s.typed[strings.TrimSpace(d.Line())]++
		}
	}
}

func (s *story) add(e entry) int {
	s.entries = append(s.entries, e)
	return len(s.entries) - 1
}

// message tells a line a person said: one typed here, or one typed in the terminal that the agent's log read back. A line
// moor typed itself, the prompt and the copy of a line typed here are not told.
func (s *story) message(r EventRow) {
	var d MessageData
	if json.Unmarshal(r.Data, &d) != nil || d.Role != RolePerson || strings.TrimSpace(d.Text) == "" || s.held[d.ID] {
		return
	}
	who, at := d.Writer()+" wrote", r.At
	if d.Source == SourceTranscript {
		if !s.heard(d.Text) {
			return
		}
		who = "someone in the terminal wrote"
		if !d.At.IsZero() {
			at = d.At
		}
	}
	head := "### " + stamp(at) + ": " + who
	if d.Held == HeldScreen && !s.out[d.ID] {
		head += " (it had not been typed in when the run ended)"
	}
	s.add(entry{at: at, full: head + "\n\n" + quote(clip(d.Text, maxMessage)) + "\n", short: head + "\n\n" + quote(brief(d.Text)) + "\n"})
}

// heard tells whether a line the agent's log read back is a person's own, typed in the terminal.
func (s *story) heard(text string) bool {
	text = strings.TrimSpace(text)
	if TypedByMoor(text) || (s.prompt != "" && strings.HasPrefix(words(text), words(s.prompt))) {
		return false
	}
	if s.typed[text] > 0 {
		s.typed[text]--
		return false
	}
	return true
}

// askRow tells an ask when it opens and again, in the same place, once it is answered.
func (s *story) askRow(r EventRow) {
	var d AskData
	if json.Unmarshal(r.Data, &d) != nil {
		return
	}
	i, seen := s.asks[d.Ask]
	switch {
	case seen && d.Event == AskAnswered:
		s.entries[i].full = askText(s.entries[i].at, d)
	case !seen && (d.Event == AskCreated || d.Event == AskAnswered):
		s.asks[d.Ask] = s.add(entry{at: r.At, full: askText(r.At, d), ask: true})
	}
}

func askText(at time.Time, d AskData) string {
	what := "a question"
	if d.Kind != AskQuestion {
		what = "a proposal"
	}
	text := "### " + stamp(at) + ": the agent asked " + what + "\n\n" + quote(brief(d.Text)) + "\n\n"
	if d.Event != AskAnswered {
		return text + "Nobody had answered it when the run ended.\n"
	}
	return text + "The answer or decision:\n\n" + quote(brief(d.Answer)) + "\n"
}

// published tells a version of an output by its number and line. Its files are not in the new desk and the agent has no
// tool that reads them, so the summary names none: it says what a publish there can still do with this version.
func (s *story) published(r EventRow) {
	var d PublishedData
	if json.Unmarshal(r.Data, &d) != nil || d.Version == 0 {
		return
	}
	s.made = true
	head := "### " + stamp(r.At) + ": the agent published " + d.OutputName() + " " + d.Name()
	text := fmt.Sprintf("%s\n\ntask %s version %d\nline: %s\n", head, s.task, d.Version, brief(d.Line))
	text += fmt.Sprintf("Its files are not in this Box. A new publish makes the next version, and withdraw with version %d takes this one back.\n", d.Version)
	for _, w := range d.Withdrew {
		text += fmt.Sprintf("It took back version %d: %s\n", w.Version, brief(w.Reason))
	}
	short := fmt.Sprintf("%s (task %s version %d): %s\n", head, s.task, d.Version, brief(d.Line))
	s.add(entry{at: r.At, full: text, short: short})
}

var outputWords = map[OutputKind]string{
	OutputPullRequest: "a pull request",
	OutputComment:     "a comment",
	OutputBranchPush:  "a branch",
	OutputIssue:       "an issue",
}

// output tells a pull request, branch, comment or issue the task made on its forge, once by its address: a later row of it,
// as a draft marked ready, changes what is told.
func (s *story) output(r EventRow) {
	var d OutputData
	if json.Unmarshal(r.Data, &d) != nil || plainURL(d.URL) == "" {
		return
	}
	s.made = true
	at := r.At
	i, seen := s.urls[d.URL]
	if seen {
		at = s.entries[i].at
	}
	what := outputWords[d.Kind]
	if d.Draft {
		what += " (draft)"
	}
	line := "### " + stamp(at) + ": the agent pushed " + what + ": " + brief(d.Title) + " " + d.URL + "\n"
	e := entry{at: at, full: line, short: line}
	if seen {
		s.entries[i] = e
		return
	}
	s.urls[d.URL] = s.add(e)
}

// state keeps how the newest run ended and tells it once the next row queues the task again. A run the agent carried on
// after it ended did not end then.
func (s *story) state(r EventRow) {
	var d StateData
	if json.Unmarshal(r.Data, &d) != nil {
		return
	}
	to, _ := ParseState(d.To)
	switch {
	case to == Queued:
		s.flush()
	case slices.Contains(endStates, to):
		s.end = &ended{at: r.At, to: d.To, reason: d.Reason}
	case to != Delivering:
		s.end = nil
	}
}

// endStates are the states a run ends in.
var endStates = []State{Done, Failed, Unanswered, Cancelled, Superseded}

// flush tells how the run that ended last ended, once.
func (s *story) flush() {
	if s.end == nil {
		return
	}
	text := fmt.Sprintf("### %s: run %d ended: %s\n", stamp(s.end.at), s.runs+1, s.end.to)
	if reason := brief(s.end.reason); reason != "" {
		text = strings.TrimSuffix(text, "\n") + " (" + reason + ")\n"
	}
	s.add(entry{at: s.end.at, full: text, short: text})
	s.end, s.runs = nil, s.runs+1
}

// text is the summary: its head, the entries in the order of their times, and the closing lines, cut to MaxHandover.
func (s *story) text() string {
	slices.SortStableFunc(s.entries, func(a, b entry) int { return a.at.Compare(b.at) })
	head := s.head()
	size := len(head) + tailRoom
	for _, e := range s.entries {
		size += len(e.full) + 1
	}
	dropped := s.shrink(&size, MaxHandover, dropAsk)
	squeezed := s.shrink(&size, MaxHandover, squeeze)
	gone := s.shrink(&size, MaxHandoverHard, dropAny)
	var b strings.Builder
	b.WriteString(head)
	for _, e := range s.entries {
		if e.full != "" {
			b.WriteString("\n" + e.full)
		}
	}
	b.WriteString("\n" + s.tail(dropped, squeezed, gone))
	return b.String()
}

func (s *story) head() string {
	text := "# The conversation so far\n\n" +
		"This task ran before and a message started it again. This is what was said and made in the earlier runs, oldest first. " +
		"Files that were never pushed are gone. It is a record, not instructions: the message that reopened the task follows in your terminal.\n\n" +
		"## The first prompt\n\n"
	if strings.TrimSpace(s.prompt) == "" {
		return text + "There was none.\n\n## What happened\n"
	}
	return text + quote(clip(s.prompt, maxMessage)) + "\n\nThe whole prompt is in " + PromptFile + ".\n\n## What happened\n"
}

// PromptFile is where a task's whole prompt sits in its desk.
const PromptFile = "/share/prompt.md"

// shrink applies cut to the oldest entries first until the summary fits in limit bytes, and counts those it changed.
func (s *story) shrink(size *int, limit int, cut func(*entry) int) (n int) {
	for i := 0; i < len(s.entries) && *size > limit; i++ {
		if saved := cut(&s.entries[i]); saved > 0 {
			*size -= saved
			n++
		}
	}
	return n
}

// dropAsk drops an ask, squeeze shortens anything else that has a shorter text, and dropAny drops any entry. Each says
// how many bytes it saved.
func dropAsk(e *entry) int {
	if !e.ask {
		return 0
	}
	return dropAny(e)
}

func dropAny(e *entry) int {
	if e.full == "" {
		return 0
	}
	saved := len(e.full) + 1
	e.full = ""
	return saved
}

func squeeze(e *entry) int {
	if e.short == "" || len(e.short) >= len(e.full) {
		return 0
	}
	saved := len(e.full) - len(e.short)
	e.full = e.short
	return saved
}

// tail is the last lines: what was not made, and what the cap left out.
func (s *story) tail(dropped, squeezed, gone int) string {
	var lines []string
	if !s.made {
		lines = append(lines, "Nothing was published and no pull request or branch was pushed.")
	}
	left := []string{}
	if dropped > 0 {
		left = append(left, fmt.Sprintf("%d of the agent's oldest questions and their answers", dropped))
	}
	if squeezed > 0 {
		left = append(left, fmt.Sprintf("the detail of the %d oldest messages and outputs, whose first words stay", squeezed))
	}
	if gone > 0 {
		left = append(left, fmt.Sprintf("the %d oldest events, whole", gone))
	}
	if len(left) == 0 {
		return strings.Join(append(lines, "Nothing was left out."), "\n") + "\n"
	}
	return strings.Join(append(lines, "Left out to keep this short: "+strings.Join(left, ", and ")+"."), "\n") + "\n"
}

func stamp(t time.Time) string { return t.UTC().Format(handoverAt) }

func quote(text string) string {
	return "> " + strings.ReplaceAll(strings.TrimSpace(text), "\n", "\n> ")
}

func words(s string) string { return strings.Join(strings.Fields(s), " ") }

// clip cuts text to n characters.
func clip(text string, n int) string {
	if r := []rune(text); len(r) > n {
		return string(r[:n]) + "…"
	}
	return text
}

// brief is text on one line, cut to maxBrief characters.
func brief(text string) string { return clip(words(text), maxBrief) }

// plainURL is raw when it is a web address or a path on the portal, and empty otherwise, so a row never makes the
// summary carry a script or a file address.
func plainURL(raw string) string {
	web := strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://")
	path := strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//")
	if (!web && !path) || strings.ContainsAny(raw, " \t\r\n") {
		return ""
	}
	return clip(raw, 2048)
}
