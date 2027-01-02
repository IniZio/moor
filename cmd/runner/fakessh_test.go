package main

import (
	"context"
	"io"
	"net"

	"github.com/IniZio/moor/internal/domain"
)

// SSH joins the stream to one end of a pipe, whose far end stands for the Box's SSH server under sshs[name].
func (h *fakeHost) SSH(_ context.Context, _ string, name domain.BoxName, _ string, resume bool) (io.ReadWriteCloser, error) {
	near, far := net.Pipe()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sshs == nil {
		h.sshs = map[domain.BoxName][]net.Conn{}
	}
	h.sshs[name] = append(h.sshs[name], far)
	h.sshResumes = append(h.sshResumes, resume)
	return near, nil
}

// sshServer is the far end of the nth connection into Box name.
func (h *fakeHost) sshServer(name domain.BoxName, n int) net.Conn {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sshs[name][n]
}
