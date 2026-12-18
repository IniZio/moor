package wire

import "encoding/json"

// TranscriptPart is the part of a line that carries rows read from the harness's log, not a state.
const TranscriptPart = "transcript"

// Transcript is rows of a harness's log, in order. A tool call comes again when it ends, and the portal keeps each row
// once by its source id.
type Transcript struct {
	Items []TranscriptItem `json:"items"`
}

// TranscriptItem is one row: Kind is "message", "tool" or "plan" and Data the row's data as the portal stores it.
type TranscriptItem struct {
	Kind string          `json:"kind"`
	Data json.RawMessage `json:"data"`
}
