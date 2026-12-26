package slacktest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// DefaultResendAfter is how long an envelope may stay unacknowledged before the fake sends it again.
const DefaultResendAfter = 3 * time.Second

// Delivery is one time the fake wrote an envelope to a connection.
type Delivery struct {
	EnvelopeID string `json:"envelope_id"`
	Type       string `json:"type"`
	// Conn is the connection it went to, numbered from 1 in the order they opened, and Attempt counts from 1.
	Conn    int `json:"conn"`
	Attempt int `json:"attempt"`
}

// Ack is what a connection sent back for an envelope.
type Ack struct {
	EnvelopeID string `json:"envelope_id"`
	// Payload is the acknowledgment's payload, empty for none.
	Payload string `json:"payload,omitempty"`
	Conn    int    `json:"conn"`
}

type conn struct {
	id   int
	out  chan []byte
	fin  chan struct{}
	once sync.Once
}

func (c *conn) finish() { c.once.Do(func() { close(c.fin) }) }

type envelope struct {
	id, kind string
	raw      []byte
	attempts int
	acked    bool
}

// sockets is the Socket Mode side of the fake: the tickets it handed out, the connections open, and the envelopes sent.
type sockets struct {
	wg      sync.WaitGroup
	conns   []*conn
	opened  int
	tickets map[string]bool
	envs    map[string]*envelope
	events  map[string]map[string]any
	sent    []Delivery
	acks    []Ack
	rr      int
	seq     int
	resend  time.Duration
	closed  bool
}

func newSockets() sockets {
	return sockets{tickets: map[string]bool{}, envs: map[string]*envelope{}, events: map[string]map[string]any{}, resend: DefaultResendAfter}
}

// openConnection is apps.connections.open: a one-use address of the fake's Socket Mode link.
func (f *Fake) openConnection(args) (map[string]any, error) {
	f.sock.seq++
	ticket := fmt.Sprintf("ticket-%d", f.sock.seq)
	f.sock.tickets[ticket] = true
	return map[string]any{"url": "ws" + strings.TrimPrefix(f.srv.URL, "http") + "/link/?ticket=" + ticket + "&app_id=" + AppID}, nil
}

// serveLink is the WebSocket a ticket opens. Slack takes no other proof from it: the link is already authenticated.
func (f *Fake) serveLink(w http.ResponseWriter, r *http.Request) {
	if !f.takeTicket(r.URL.Query().Get("ticket")) {
		http.Error(w, "invalid ticket", http.StatusForbidden)
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	c := f.join()
	if c == nil {
		_ = ws.Close(websocket.StatusGoingAway, "closed")
		return
	}
	defer f.sock.wg.Done()
	go f.write(ws, c)
	f.read(ws, c)
}

func (f *Fake) takeTicket(ticket string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	ok := f.sock.tickets[ticket] && !f.sock.closed
	delete(f.sock.tickets, ticket)
	return ok
}

// join adds a connection and greets it, nil when the fake is closing.
func (f *Fake) join() *conn {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sock.closed {
		return nil
	}
	f.sock.wg.Add(1)
	f.sock.opened++
	c := &conn{id: f.sock.opened, out: make(chan []byte, 256), fin: make(chan struct{})}
	f.sock.conns = append(f.sock.conns, c)
	hello, _ := json.Marshal(map[string]any{
		"type": "hello", "num_connections": len(f.sock.conns), "connection_info": map[string]any{"app_id": AppID},
		"debug_info": map[string]any{"host": "fakeslack", "build_number": 1, "approximate_connection_time": 1800},
	})
	c.out <- hello
	return c
}

// write sends what is queued for the connection, then what is left when it finishes, and closes it.
func (f *Fake) write(ws *websocket.Conn, c *conn) {
	send := func(msg []byte) { _ = ws.Write(context.Background(), websocket.MessageText, msg) }
	for {
		select {
		case msg := <-c.out:
			send(msg)
		case <-c.fin:
			for len(c.out) > 0 {
				send(<-c.out)
			}
			_ = ws.Close(websocket.StatusNormalClosure, "")
			return
		}
	}
}

// read takes the acknowledgments a connection sends until it closes, then forgets it.
func (f *Fake) read(ws *websocket.Conn, c *conn) {
	defer f.leave(c)
	for {
		_, data, err := ws.Read(context.Background())
		if err != nil {
			return
		}
		f.ack(c, data)
	}
}

func (f *Fake) leave(c *conn) {
	c.finish()
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, o := range f.sock.conns {
		if o == c {
			f.sock.conns = append(f.sock.conns[:i], f.sock.conns[i+1:]...)
			return
		}
	}
}

func (f *Fake) ack(c *conn, data []byte) {
	var msg struct {
		EnvelopeID string          `json:"envelope_id"`
		Payload    json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(data, &msg) != nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sock.acks = append(f.sock.acks, Ack{EnvelopeID: msg.EnvelopeID, Payload: string(msg.Payload), Conn: c.id})
	if env := f.sock.envs[msg.EnvelopeID]; env != nil {
		env.acked = true
	}
}

// enqueue makes an envelope of the payload and sends it to one open connection, with the mutex held. It is sent
// again, to the next connection, each time it stays unacknowledged for the resend delay.
func (f *Fake) enqueue(kind string, payload map[string]any) string {
	f.sock.seq++
	env := &envelope{id: fmt.Sprintf("envelope-%d", f.sock.seq), kind: kind}
	env.raw, _ = json.Marshal(map[string]any{"envelope_id": env.id, "type": kind, "accepts_response_payload": false, "payload": payload})
	f.sock.envs[env.id] = env
	f.deliver(env)
	return env.id
}

func (f *Fake) deliver(env *envelope) {
	if n := len(f.sock.conns); n > 0 {
		c := f.sock.conns[f.sock.rr%n]
		f.sock.rr++
		env.attempts++
		f.sock.sent = append(f.sock.sent, Delivery{EnvelopeID: env.id, Type: env.kind, Conn: c.id, Attempt: env.attempts})
		select {
		case c.out <- env.raw:
		default:
		}
	}
	if d := f.sock.resend; d > 0 && !f.sock.closed {
		time.AfterFunc(d, func() { f.resend(env.id) })
	}
}

func (f *Fake) resend(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if env := f.sock.envs[id]; env != nil && !env.acked && !f.sock.closed {
		f.deliver(env)
	}
}

// SetResendAfter sets how long an envelope may stay unacknowledged before it is sent again; zero never resends.
func (f *Fake) SetResendAfter(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sock.resend = d
}

// Redeliver sends the envelope again now, to the next open connection, acknowledged or not.
func (f *Fake) Redeliver(envelopeID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	env := f.sock.envs[envelopeID]
	if env == nil {
		return fmt.Errorf("no envelope %q was sent", envelopeID)
	}
	f.deliver(env)
	return nil
}

// Disconnect tells every open connection why, as Slack's disconnect message does (warning, refresh_requested or
// link_disabled), and closes it.
func (f *Fake) Disconnect(reason string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	msg, _ := json.Marshal(map[string]any{"type": "disconnect", "reason": reason, "debug_info": map[string]any{"host": "fakeslack"}})
	for _, c := range f.sock.conns {
		c.out <- msg
		c.finish()
	}
}

// Connections tells how many Socket Mode connections are open.
func (f *Fake) Connections() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sock.conns)
}

// WaitConnections waits until n connections are open, and tells whether they were before the time ran out.
func (f *Fake) WaitConnections(n int, within time.Duration) bool {
	return waitFor(within, func() bool { return f.Connections() == n })
}

func waitFor(within time.Duration, ok func() bool) bool {
	for deadline := time.Now().Add(within); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return true
		}
	}
	return ok()
}

// Deliveries lists each write of an envelope to a connection, oldest first.
func (f *Fake) Deliveries() []Delivery {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Delivery(nil), f.sock.sent...)
}

// Acks lists the acknowledgments the connections sent, oldest first.
func (f *Fake) Acks() []Ack {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Ack(nil), f.sock.acks...)
}

// Unacked lists the ids of the envelopes no connection has acknowledged, oldest first.
func (f *Fake) Unacked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for i := 1; i <= f.sock.seq; i++ {
		if env := f.sock.envs[fmt.Sprintf("envelope-%d", i)]; env != nil && !env.acked {
			out = append(out, env.id)
		}
	}
	return out
}

func (f *Fake) closeSockets() {
	f.mu.Lock()
	f.sock.closed = true
	for _, c := range f.sock.conns {
		c.finish()
	}
	f.mu.Unlock()
	f.sock.wg.Wait()
}
