package main

import (
	"context"
	"errors"
	"io"

	"github.com/IniZio/moor/internal/domain"
)

func (h *fakeHost) Screen(context.Context, string, domain.BoxName, bool) (io.ReadWriteCloser, error) {
	return nil, errors.New("fake host: no screen")
}
