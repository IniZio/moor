package web

import (
	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

// goneNote is the row that stands where the message box would be once the task's containers are removed.
const goneNote = "Re-run starts it again with the same input."

type messageMode string

const (
	messageNone   messageMode = ""
	messageForm   messageMode = "form"
	messageGone   messageMode = "gone"
	messageLocked messageMode = "locked"
	// messageHeld is a form shut because another person holds the keyboard.
	messageHeld messageMode = "held"
)

// messageView is the message box: a form, a gone or locked line, or nothing.
type messageView struct {
	Mode        messageMode
	Placeholder string
}

// heldBy shuts a message form for a viewer who is not the one holding the keyboard, and says who does. A viewer who holds
// it, or a box that is no form, is left as it is.
func (m messageView) heldBy(holder, viewer domain.Person, name string) messageView {
	if m.Mode != messageForm || holder == "" || holder == viewer {
		return m
	}
	return messageView{Mode: messageHeld, Placeholder: conversation.SeatHeld(name).Error()}
}

// turnAgent is the task's agent as a person would call it, or the agent without a name.
func turnAgent(v runView) string { return agentOr(v.Facts.Harness, "the agent") }

// askingAgent is turnAgent at the start of a sentence.
func askingAgent(v runView) string { return agentOr(v.Facts.Harness, "The agent") }

// agentOr is the agent's name, or fallback when the task does not know it.
func agentOr(name, fallback string) string {
	if name == "" {
		return fallback
	}
	return name
}

// messageOf decides what stands at the foot of Summary and of each part. A running task takes a message, and so does a
// done one whose containers are kept, which reopens once its agent starts on it. A done, failed or unanswered task whose
// containers are gone takes one too, which starts it again from its prompt. A person who may only read gets the
// sentence that says so, whatever the state.
func messageOf(t domain.Task, v runView) messageView {
	switch {
	case v.Locked != "":
		return messageView{Mode: messageLocked}
	case t.State == domain.Running && v.WaitsFor != nil:
		return messageView{Mode: messageForm, Placeholder: "Message " + turnAgent(v) + ". It reads it when the wait ends."}
	case t.State == domain.Running:
		return messageView{Mode: messageForm, Placeholder: "Message " + turnAgent(v)}
	case conversation.WaitsStart(t.State):
		return messageView{Mode: messageForm, Placeholder: "Message " + turnAgent(v) + ". It reads it once it starts."}
	case t.State == domain.Done && !v.ContainersGone:
		return messageView{Mode: messageForm, Placeholder: "Message " + turnAgent(v) + " to start it again"}
	case t.Ended() && v.ContainersGone:
		return messageView{Mode: messageForm, Placeholder: "Message " + turnAgent(v) + " to start it again from the task's prompt. Files it never pushed are gone."}
	case t.State == domain.Done, t.State == domain.Cancelled, t.State == domain.Superseded:
		return messageView{Mode: messageGone, Placeholder: goneNote}
	}
	return messageView{Mode: messageNone}
}
