package web

import (
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// goneNote is the row that stands where the message box would be once the task's containers are removed.
const goneNote = "Containers were removed. Re-run starts it again with the same input."

type messageMode string

const (
	messageNone   messageMode = ""
	messageForm   messageMode = "form"
	messageGone   messageMode = "gone"
	messageLocked messageMode = "locked"
)

// messageView is the message box: a form, a gone or locked line, or nothing. Kept says how long containers stay.
type messageView struct {
	Mode        messageMode
	Placeholder string
	Kept        string
}

// messageOf decides what stands at the foot of Summary and of each part. Only a running task, or a done one whose
// containers are kept, takes a message: Steer is the one transition that reopens a task, and it leaves a failed
// task failed. A person who may only read gets the sentence that says so, whatever the state.
func messageOf(t domain.Task, v runView) messageView {
	removed := strings.HasPrefix(v.Containers, "Containers removed ")
	switch {
	case v.Locked != "":
		return messageView{Mode: messageLocked}
	case t.State == domain.Running && v.WaitsFor != nil:
		return messageView{Mode: messageForm, Placeholder: "Message the agent. It reads it when the wait ends."}
	case t.State == domain.Running:
		return messageView{Mode: messageForm, Placeholder: "Message the agent"}
	case t.State == domain.Done && !removed:
		return messageView{Mode: messageForm, Placeholder: "Message the agent. It starts again where it stopped.", Kept: keptNote(v.Containers)}
	case t.State == domain.Done, t.State == domain.Cancelled, t.State == domain.Superseded:
		return messageView{Mode: messageGone, Placeholder: goneNote}
	}
	return messageView{Mode: messageNone}
}

// keptNote is the part of the containers line that says until when they are kept. The line may lead with the Box's
// state, which the box has no room for.
func keptNote(line string) string {
	i := strings.Index(line, "Containers kept until ")
	if i < 0 {
		return ""
	}
	return strings.TrimSuffix(line[i:], " for follow-up.")
}
