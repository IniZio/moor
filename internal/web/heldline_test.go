package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func queuedDeps(k *keyboard, m *msgLog, state domain.State) Deps {
	d := msgDeps(&questions{}, k, m)
	d.Tasks = oneTask{t: domain.Task{ID: "7", State: state}}
	return d
}

func TestALineTypedToAQueuedTaskIsKeptHeldAndNotTyped(t *testing.T) {
	for _, state := range []domain.State{domain.Queued, domain.Starting} {
		k, m := &keyboard{}, &msgLog{}
		srv := askServer(t, queuedDeps(k, m, state))
		if code := typeLine(t, srv, "Mia", "skip the legacy package"); code != http.StatusNoContent {
			t.Fatalf("%s: status %d", state, code)
		}
		got := m.got()
		if len(got) != 1 || got[0].Held != domain.HeldStart || got[0].ID == "" || got[0].By != "Mia" {
			t.Fatalf("%s: rows %+v", state, got)
		}
		if typed := k.typed(); len(typed) != 0 {
			t.Fatalf("%s: typed %q to a task with no agent yet", state, typed)
		}
	}
}

func TestTheMessageBoxSendsWithNoToastOnceTheLineIsInTheThread(t *testing.T) {
	for _, d := range []Deps{queuedDeps(&keyboard{}, &msgLog{}, domain.Queued), queuedDeps(&keyboard{}, &msgLog{}, domain.Running), queuedDeps(&keyboard{held: true}, &msgLog{}, domain.Running)} {
		srv := askServer(t, d)
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/tasks/7/input", strings.NewReader(url.Values{"text": {"hi"}}.Encode()))
		req.Header.Set("X-User", "Mia")
		req.Header.Set("HX-Request", "true")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("status %d, want 204 with no toast", resp.StatusCode)
		}
	}
}

func TestAQueuedTaskTakesAMessage(t *testing.T) {
	for _, state := range []domain.State{domain.Queued, domain.Starting} {
		if m := messageOf(domain.Task{State: state}, runView{}); m.Mode != messageForm || m.Placeholder != "Message the agent. It reads it once it starts." {
			t.Errorf("%s: %+v", state, m)
		}
	}
}

func heldRows(t *testing.T, waits string, out bool) []domain.EventRow {
	t.Helper()
	b, _ := json.Marshal(domain.MessageData{Role: domain.RolePerson, By: "Mia", Text: "skip the legacy package", Source: domain.SourceTyped, ID: "line-a", Held: waits})
	rows := []domain.EventRow{{Seq: 1, Kind: domain.KindMessage, Data: b}}
	if out {
		n, _ := json.Marshal(domain.NoteData{Text: domain.NoteText(domain.PhaseLineOut, "line-a")})
		rows = append(rows, domain.EventRow{Seq: 2, Kind: domain.KindNote, Data: n})
	}
	return rows
}

func noteOf(th thread) string {
	for _, it := range th.Items {
		if it.Kind == itemPerson && strings.Contains(strings.Join(it.Paras, " "), "legacy") {
			return it.Note
		}
	}
	return "(no line)"
}

func TestAHeldLineSaysWhatItWaitsForUntilItGoesIn(t *testing.T) {
	cases := []struct {
		name  string
		task  domain.Task
		waits string
		out   bool
		want  string
	}{
		{"queued", domain.Task{State: domain.Queued, Harness: "claude"}, domain.HeldStart, false, "claude has not started yet. Your line goes out once it has."},
		{"no harness", domain.Task{State: domain.Starting}, domain.HeldStart, false, "The agent has not started yet. Your line goes out once it has."},
		{"dialog", domain.Task{State: domain.Running, Harness: "claude"}, domain.HeldScreen, false, "claude is not ready for input. Your line goes out once it is."},
		{"gone in", domain.Task{State: domain.Running, Harness: "claude"}, domain.HeldStart, true, ""},
		{"ended", domain.Task{State: domain.Failed, Harness: "claude"}, domain.HeldStart, false, "Not sent: the task ended."},
		{"done", domain.Task{State: domain.Done, Harness: "claude"}, domain.HeldScreen, false, "Not sent: the task ended."},
		{"typed at once", domain.Task{State: domain.Running}, "", false, ""},
	}
	for _, c := range cases {
		th := threadFor(c.task, heldRows(t, c.waits, c.out), "", personNames{}, "Mia")
		if got := noteOf(th); got != c.want {
			t.Errorf("%s: note %q, want %q", c.name, got, c.want)
		}
	}
}

func TestTheHeldNoteIsDrawnUnderTheLine(t *testing.T) {
	html := renderOf(t, messageRow(threadItem{Kind: itemPerson, Paras: []string{"x"}, Note: "Not sent: the task ended."}))
	if !strings.Contains(html, `<small class="mo-held-note">Not sent: the task ended.</small>`) {
		t.Errorf("html %s", html)
	}
}
