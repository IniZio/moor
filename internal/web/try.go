package web

import "github.com/IniZio/moor/internal/domain"

func draftOf(t domain.Task) string { return string(t.DraftOf) }
