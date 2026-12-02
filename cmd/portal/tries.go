package main

import (
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/inbound"
)

// homeTries starts a Try through the inbound service and reads it back from the store.
type homeTries struct {
	*inbound.Service
	*store.Store
}
