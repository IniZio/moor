package main

import (
	"context"
	"io"

	"github.com/IniZio/moor/internal/domain"
)

// SSH gives an echoing stream that first says which Box it reached and the key it was given.
func (h *fakeHost) SSH(_ context.Context, _ string, box domain.BoxName, key string, _ bool) (io.ReadWriteCloser, error) {
	t := &echoTTY{mode: "ssh", box: box, out: make(chan []byte, 16), closed: make(chan struct{})}
	t.out <- []byte("box " + string(box) + " key " + key + "\n")
	return t, nil
}
