package domain

// Typist is who wrote a line moor types into an agent's terminal: moor itself, or a person whose line moor carried.
type Typist string

// The two writers of a typed line.
const (
	TypistMoor   Typist = "moor"
	TypistPerson Typist = "person"
)

// Typed marks a row of the agent's log as the copy of a line moor typed: the line's id, empty for one sent with none, and
// who wrote it. A row the log tells with no mark is a line moor did not type, or one a runner before the mark read back.
type Typed struct {
	ID string `json:"id,omitempty"`
	By Typist `json:"by"`
}

// Speaker is who said a message: moor for the log's copy of a line moor typed itself, else the row's role. The page,
// task_read and the handover summary read a line's speaker here, and only here.
func (d MessageData) Speaker() string {
	if d.Typed != nil && d.Typed.By == TypistMoor {
		return string(TypistMoor)
	}
	return d.Role
}
