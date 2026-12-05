package web

import (
	"context"
	"net"
	"net/http"
	"time"
)

// RequestDeadline is how long the portal gives a request to arrive and its answer to leave. Routes that live longer
// manage their own deadlines.
const RequestDeadline = 30 * time.Second

// HTTPServer serves h with deadline as its read and write timeouts, a third of it to read the headers and four times
// it for an idle connection. Every request's context derives from base.
func HTTPServer(h http.Handler, base context.Context, deadline time.Duration) *http.Server {
	return &http.Server{
		Handler:           h,
		BaseContext:       func(net.Listener) context.Context { return base },
		ReadHeaderTimeout: deadline / 3,
		ReadTimeout:       deadline,
		WriteTimeout:      deadline,
		IdleTimeout:       4 * deadline,
	}
}
