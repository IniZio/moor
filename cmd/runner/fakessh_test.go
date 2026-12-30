package main

import (
	"context"
	"errors"
	"io"

	"github.com/IniZio/moor/internal/domain"
)

// SSH reaches no SSH server: these tests carry no SSH.
func (h *fakeHost) SSH(context.Context, string, domain.BoxName, string) (io.ReadWriteCloser, error) {
	return nil, errors.New("fake host: no SSH server")
}
