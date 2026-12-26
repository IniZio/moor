package slacktest

import (
	"encoding/json"
	"net/http"
	"strings"
)

// serveAdmin is what a person at a terminal uses beside the portal: the records as JSON under /_fake/, and POSTs that
// send an event or break the link.
func (f *Fake) serveAdmin(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/_fake/")
	if r.Method == http.MethodGet {
		f.adminRead(w, r, name)
		return
	}
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	switch name {
	case "mention":
		adminSend(w, r, f.SendMention)
	case "message":
		adminSend(w, r, f.SendMessage)
	case "press":
		adminSend(w, r, f.PressButton)
	case "redeliver":
		adminDone(w, f.Redeliver(r.URL.Query().Get("envelope")))
	case "disconnect":
		f.Disconnect(r.URL.Query().Get("reason"))
		adminDone(w, nil)
	default:
		http.NotFound(w, r)
	}
}

func (f *Fake) adminRead(w http.ResponseWriter, r *http.Request, name string) {
	lists := map[string]func() any{
		"calls": func() any { return f.Calls() }, "messages": func() any { return f.Messages() },
		"reactions": func() any { return f.Reactions() }, "ephemerals": func() any { return f.Ephemerals() },
		"acks": func() any { return f.Acks() }, "deliveries": func() any { return f.Deliveries() },
	}
	list, ok := lists[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(list())
}

func adminSend[T any](w http.ResponseWriter, r *http.Request, send func(T) (Sent, error)) {
	var in T
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	sent, err := send(in)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(sent)
}

func adminDone(w http.ResponseWriter, err error) {
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
