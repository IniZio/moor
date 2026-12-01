package web

import (
	"github.com/IniZio/moor/internal/domain"
)

// chipView is one output a task row shows after its title. Kind is the chip's class: pr, comment, issue or page.
type chipView struct {
	Kind string
	Text string
}

// producedItem is one output on the Produced strip, linked when URL is set and drawn in mono when Mono is.
type producedItem struct {
	Text string
	URL  string
	Mono bool
}

// producedView is the Produced strip. None is the sentence shown when Items is empty, and the strip is not drawn
// when both are empty.
type producedView struct {
	Items []producedItem
	None  string
}

func chipsOf(_ domain.TaskListing) []chipView { return nil }

func producedOf(_ domain.Task, _ []domain.EventRow) producedView { return producedView{} }
