package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/web"
)

// drafts reads the text a person tries as a task spec and starts it once.
type drafts struct{ events *inbound.Service }

func (d drafts) Try(ctx context.Context, path, text, input string, by domain.Person, sight domain.Sight) (task.Outcome, error) {
	spec, err := yamlfile.ParseTaskSpec([]byte(text))
	if err != nil {
		return task.Outcome{}, &web.DraftError{Problem: strings.TrimPrefix(err.Error(), yamlfile.ErrInvalid.Error()+": ")}
	}
	out, err := d.events.Try(ctx, domain.SpecFile{File: path, Spec: spec}, input, by, sight)
	if err != nil {
		return out, fmt.Errorf("try %s: %w", path, err)
	}
	return out, nil
}
