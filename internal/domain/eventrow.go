package domain

import (
	"encoding/json"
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
	Version  int    `json:"version"`
	Line     string `json:"line"`
	Summary  string `json:"summary,omitempty"`
	EntryURL string `json:"entry_url"`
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
	AskCreated    AskEvent = "created"
	AskAnswered   AskEvent = "answered"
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

type ErrorData struct {
	Text string `json:"text"`
}
