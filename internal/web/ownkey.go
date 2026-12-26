package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/IniZio/moor/internal/domain"
)

// missingKey is the refusal of a start by hand for an agent key the person lacks, false for any other error.
func missingKey(err error) (*domain.MissingKeyError, bool) {
	var m *domain.MissingKeyError
	return m, errors.As(err, &m)
}

// missingKeyText is the refusal as a sentence for the API and the MCP tools, with where the person sets the key.
func missingKeyText(m *domain.MissingKeyError) string {
	return m.Error() + " Set it at " + setKeyHref(m.Key) + "."
}

// keyGoneText words a line refused because the starter of the ended task it would start again has no agent key now,
// naming them, and tells whether err was one.
func (s *server) keyGoneText(ctx context.Context, err error) (string, bool) {
	var gone *domain.KeyGoneError
	if !errors.As(err, &gone) {
		return "", false
	}
	return "Not sent: " + s.namesOf(ctx, gone.Holder).label(gone.Holder) + " has no agent key now. Re-run to use yours.", true
}

// refuseMissingKey answers a start refused for a key the person lacks, and tells whether err was one. The API gets the
// agent, the key and where to set it. Home's box gets the line under it, its prompt kept; any other page a toast.
func refuseMissingKey(w http.ResponseWriter, r *http.Request, err error) bool {
	m, ok := missingKey(err)
	if !ok {
		return false
	}
	if !isHTMX(r) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": missingKeyText(m), "agent": m.Agent, "key": m.Key, "set_url": setKeyHref(m.Key)})
		return true
	}
	w.Header().Set("HX-Reswap", "none")
	render(w, r, http.StatusConflict, keyRefusedResponse(m, r.PostForm.Get("hero") != ""))
	return true
}

// keysLacked maps each agent to the agent key it needs that the signed-in person has stored no value of.
func (s *server) keysLacked(ctx context.Context) map[string]string {
	who := personOf(ctx)
	if s.deps.Settings == nil || !who.Decides() {
		return nil
	}
	keys, err := s.deps.Settings.YourKeys(ctx, who)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, k := range keys {
		if k.Stored() {
			continue
		}
		for _, h := range k.Harnesses {
			out[h] = k.Connection
		}
	}
	return out
}

// keyNote says whose agent key the task's model calls go out on: its starter's for a task a person started, else the
// organisation's. Empty when its agent needs no key.
func (s *server) keyNote(ctx context.Context, t domain.Task, n personNames) string {
	if !s.needsKey(ctx, t.Harness) {
		return ""
	}
	if who, ok := t.KeyHolder(); ok {
		return n.label(who) + "'s key"
	}
	return "organisation key"
}

func (s *server) needsKey(ctx context.Context, harness string) bool {
	if s.deps.Settings == nil {
		return false
	}
	set, err := s.deps.Settings.Newest(ctx)
	if err != nil {
		return false
	}
	_, ok := set.HarnessKey(harness)
	return ok
}

// savedKeyNote says whose key a saved task's runs use: the team's when a schedule or an event starts it, and the
// person's own when someone runs it. Empty when its agent needs no key.
func (s *server) savedKeyNote(ctx context.Context, agent string, starts startsView) string {
	if !s.needsKey(ctx, agent) {
		return ""
	}
	if starts.Glyph == "hand" {
		return "your key when you run it"
	}
	return "organisation key on its own, your key when you run it"
}
