package web

import (
	"github.com/IniZio/moor/internal/domain"
)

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

func messageOf(_ domain.Task, _ runView) messageView { return messageView{Mode: messageNone} }
