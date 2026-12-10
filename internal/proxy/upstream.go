package proxy

import (
	"crypto/tls"
	"net"
	"net/http"
	"time"

	"github.com/elazarl/goproxy"
)

// newTransport keeps idle the connections of a package install, which opens about 50 to one registry.
func newTransport(upstream *tls.Config) *http.Transport {
	return &http.Transport{
		TLSClientConfig: upstream, DialContext: (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSHandshakeTimeout: handshakeTimeout, MaxIdleConnsPerHost: 64, IdleConnTimeout: time.Minute,
	}
}

// roundTrip speaks HTTP/2 upstream only for a client that does, since requests from separate HTTP/1.1 connections
// would share one upstream connection and wait for each other. It answers 502 with the reason when the upstream
// cannot be reached, where an intercepted tunnel would otherwise just close.
func (p *Proxy) roundTrip(r *http.Request, _ *goproxy.ProxyCtx) (*http.Response, error) {
	tr := p.gp.Tr
	if r.ProtoMajor == 2 {
		tr = p.http2
	}
	resp, err := tr.RoundTrip(r)
	if err != nil {
		return goproxy.NewResponse(r, "text/plain; charset=utf-8", http.StatusBadGateway, "the proxy could not reach the upstream: "+err.Error()+"\n"), nil
	}
	return resp, nil
}
