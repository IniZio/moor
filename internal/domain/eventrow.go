package domain

import (
	"cmp"
	"encoding/json"
	"strings"
	"time"
)

// EventKind is the kind column of a task_events row, which says how to read its data.
type EventKind string

const (
	KindState     EventKind = "state"
	KindNote      EventKind = "note"
	KindBox       EventKind = "box"
	KindHome      EventKind = "home"
	KindPublished EventKind = "published"
	KindDelivered EventKind = "delivered"
	KindPolicy    EventKind = "policy"
	KindError     EventKind = "error"
	// KindOutput is a row of one write of the task that its forge accepted.
	KindOutput EventKind = "output"
	// KindAsk is a row of one change to an ask of the task's agent, so a watcher of the stream sees an ask open and close.
	KindAsk EventKind = "ask"
	// KindMessage is a line of the conversation with the task's agent: one a person typed, or one read from the agent's own log.
	KindMessage EventKind = "message"
	// KindTool is a tool call of the agent and where it stands.
	KindTool EventKind = "tool"
	// KindPlan is the agent's plan as it stands.
	KindPlan EventKind = "plan"
)

// EventRow is one row of a task's history. Seq is strictly increasing within the task.
type EventRow struct {
	Task TaskID
	Seq  int64
	At   time.Time
	Kind EventKind
	Data json.RawMessage
}

type StateData struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Reason string `json:"reason"`
}

type NoteData struct {
	Text string `json:"text"`
}

// BoxData is a row about one Box. Name is its BoxName's Field, empty for MainBox and on rows from before named Boxes.
type BoxData struct {
	Name       string   `json:"name,omitempty"`
	Gen        int64    `json:"gen"`
	HomeCommit string   `json:"home_commit"`
	State      BoxState `json:"state,omitempty"`
	Detail     string   `json:"detail,omitempty"`
}

type PublishedData struct {
	Version int `json:"version"`
	// Output is the output published and Rev its version of it, both empty on rows from before a task had several.
	Output string `json:"output,omitempty"`
	Rev    int    `json:"rev,omitempty"`
	// File is the entry when it is a file and no page.
	File     *PublishedFile `json:"file,omitempty"`
	Line     string         `json:"line"`
	Summary  string         `json:"summary,omitempty"`
	EntryURL string         `json:"entry_url"`
	// Files says the version was published as files, so the pictures its summary names are among them.
	Files bool `json:"files,omitempty"`
	// Report says the summary is the page's own markdown, which the Run page shows once, in the page.
	Report bool `json:"report,omitempty"`
	// Withdrew lists the earlier versions this one took back.
	Withdrew []Withdrawal `json:"withdrew,omitempty"`
	// Raised, Counts and Worst say how the summary's case rows came out, made once at publish from one reading of the
	// rows so a list can show them without the summary: Raised counts the rows a person must see (RaisedCounts), Counts
	// all rows in the task's own words, Worst the outcome that needs the most attention.
	Raised string  `json:"raised,omitempty"`
	Counts string  `json:"counts,omitempty"`
	Worst  Outcome `json:"worst,omitempty"`
}

// DeliveredData is an answer written to its target. URL is the answer's own page, empty on rows from before it was kept.
type DeliveredData struct {
	Target     string `json:"target"`
	ExternalID string `json:"external_id"`
	Version    int    `json:"version"`
	URL        string `json:"url,omitempty"`
}

// AskEvent is what happened to an ask.
type AskEvent string

const (
	AskCreated  AskEvent = "created"
	AskAnswered AskEvent = "answered"
	// AskSuperseded is read from the rows an older desk's relaunch left. Nothing writes it now.
	AskSuperseded AskEvent = "superseded"
)

// AskData is an ask row. Text is the question and Answer the reply, each cut to AskTextMax runes: the ask route has the whole.
type AskData struct {
	Ask    int64    `json:"ask"`
	Kind   AskKind  `json:"kind"`
	Event  AskEvent `json:"event"`
	Text   string   `json:"text"`
	Answer string   `json:"answer,omitempty"`
}

const AskTextMax = 200

// AskDataOf is the row for an event of an ask.
func AskDataOf(a Ask, ev AskEvent) AskData {
	d := AskData{Ask: a.ID, Kind: a.Kind, Event: ev, Text: shortText(a.Text)}
	if ev == AskAnswered {
		d.Answer = shortText(a.Answer)
	}
	return d
}

func shortText(s string) string {
	if r := []rune(s); len(r) > AskTextMax {
		return string(r[:AskTextMax]) + "…"
	}
	return s
}

// Roles of a message row.
const (
	RolePerson = "person"
	RoleAgent  = "agent"
)

// Sources of a message row.
const (
	SourceTyped      = "typed"
	SourceTranscript = "transcript"
)

// MessageData is one line of the conversation. By is the person who typed it, empty for the agent. Source says where
// the row came from. ID is the source's stable id for a line read from a log, so a second read adds nothing; it is
// empty for a typed line.
type MessageData struct {
	Role   string `json:"role"`
	By     Person `json:"by,omitempty"`
	Text   string `json:"text"`
	Source string `json:"source,omitempty"`
	ID     string `json:"id,omitempty"`
	// At is when the source says the line was written, for a line read from a log: the row's own time is when it was
	// recorded, which a batch makes later. Zero on a typed line.
	At time.Time `json:"at,omitzero"`
	// Held says what a typed line waits for when it did not go in at once: HeldStart or HeldScreen, empty for a line
	// typed in at once. A held line has an ID, which the note of PhaseLineOut names once it went in.
	Held string `json:"held,omitempty"`
	// Origin is who wrote a line outside moor and where, such as a comment on GitHub; By is empty then.
	Origin *Origin `json:"origin,omitempty"`
	// Note is what a person reads under a reply posted outside moor, such as where it went when not where it was asked.
	Note string `json:"note,omitempty"`
	// Typed marks the log's copy of a line moor typed, with who wrote it, as the runner that typed it knows.
	Typed *Typed `json:"typed,omitempty"`
}

// Origin is the surface, the writer's account there, the source's id of the text and its address.
type Origin struct {
	Surface string `json:"surface"`
	Account string `json:"account"`
	Ref     string `json:"ref"`
	URL     string `json:"url"`
}

// Writer is who wrote the line: the person, or the account and surface. A comment whose source gave no account is
// still someone's, so the name is never empty.
func (d MessageData) Writer() string {
	if d.Origin != nil {
		return cmp.Or(d.Origin.Account, "Someone") + " on " + d.Origin.Surface
	}
	return string(d.By)
}

// lineAnswer ends what Line puts before the text of a line written outside moor.
const lineAnswer = "; answer with the reply tool:\n\n"

// Line is what the agent is typed: the text, after who wrote it and where when it came from outside moor. A line whose
// source gave no address says who wrote it and no place.
func (d MessageData) Line() string {
	if d.Origin == nil {
		return d.Text
	}
	where := ""
	if d.Origin.URL != "" {
		where = " at " + d.Origin.URL
	}
	return d.Writer() + " wrote" + where + lineAnswer + d.Text
}

// PromptText is the text of a prompt that Line made, without who wrote it and where: what the person asked.
func PromptText(prompt string) string {
	if _, text, ok := strings.Cut(prompt, lineAnswer); ok {
		return text
	}
	return prompt
}

// What a held line waits for: the agent to start, or the agent to finish what is on its screen.
const (
	HeldStart  = "start"
	HeldScreen = "screen"
)

// Statuses of a tool call, as ACP names them.
const (
	ToolPending    = "pending"
	ToolInProgress = "in_progress"
	ToolCompleted  = "completed"
	ToolFailed     = "failed"
)

// ToolData is a tool call of the agent. Title is its one-line summary.
type ToolData struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
	// Detail is what the call was given in full, such as the whole command Title shortens. Empty when Title says it all.
	Detail  string    `json:"detail,omitempty"`
	Status  string    `json:"status"`
	Started time.Time `json:"started,omitzero"`
	Ended   time.Time `json:"ended,omitzero"`
}

// PlanEntry is one step of the agent's plan; Status is one of the tool statuses.
type PlanEntry struct {
	Text   string `json:"text"`
	Status string `json:"status"`
}

// PlanData is the agent's plan as it stands.
type PlanData struct {
	// ID is the source's stable id of the plan, empty for a plan with none, so a second read of a log adds nothing.
	ID      string      `json:"id,omitempty"`
	Entries []PlanEntry `json:"entries"`
}

// TranscriptRow is a row read from a harness's log: Kind is KindMessage, KindTool or KindPlan and Data the JSON of its
// MessageData, ToolData or PlanData.
type TranscriptRow struct {
	Kind EventKind
	Data json.RawMessage
}

type ErrorData struct {
	Text string `json:"text"`
}
