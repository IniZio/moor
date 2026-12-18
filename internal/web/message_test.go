package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// msgLog keeps the conversation rows the portal records.
type msgLog struct {
	mu   sync.Mutex
	rows []domain.MessageData
}

func (m *msgLog) RecordMessage(_ context.Context, _ domain.TaskID, d domain.MessageData) (task.Outcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows = append(m.rows, d)
	return task.Outcome{}, nil
}

func (m *msgLog) got() []domain.MessageData {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]domain.MessageData(nil), m.rows...)
}

func typeLine(t *testing.T, srv *httptest.Server, person, text string) int {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"text": text})
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/tasks/7/input", strings.NewReader(string(b)))
	req.Header.Set("X-User", person)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func msgDeps(q *questions, k Terminals, m *msgLog) Deps {
	d := askDeps(q, k)
	d.Messages = m
	return d
}

func TestALineAPersonTypedIsKeptAsTheirMessage(t *testing.T) {
	k, m := &keyboard{}, &msgLog{}
	srv := askServer(t, msgDeps(&questions{}, k, m))
	if code := typeLine(t, srv, "Mia", "also add a test"); code != http.StatusNoContent {
		t.Fatalf("status %d", code)
	}
	want := domain.MessageData{Role: domain.RolePerson, By: "Mia", Text: "also add a test", Source: domain.SourceTyped}
	if got := m.got(); len(got) != 1 || got[0] != want {
		t.Errorf("rows %+v, want %+v", got, want)
	}
}

func TestALineTheRunnerHoldsIsKeptToo(t *testing.T) {
	k, m := &keyboard{held: true}, &msgLog{}
	srv := askServer(t, msgDeps(&questions{}, k, m))
	typeLine(t, srv, "Mia", "wait for it")
	if got := m.got(); len(got) != 1 || got[0].Text != "wait for it" {
		t.Errorf("rows %+v", got)
	}
}

func TestALineThatWasRefusedIsNotKept(t *testing.T) {
	k, m := &keyboard{err: domain.ErrRefused}, &msgLog{}
	srv := askServer(t, msgDeps(&questions{}, k, m))
	if code := typeLine(t, srv, "Mia", "too late"); code == http.StatusNoContent {
		t.Fatal("the line was typed")
	}
	if got := m.got(); len(got) != 0 {
		t.Errorf("rows %+v", got)
	}
}

func TestAnAnswerToAnAskIsNotAMessage(t *testing.T) {
	q, k, m := &questions{}, &keyboard{}, &msgLog{}
	srv := askServer(t, msgDeps(q, k, m))
	callTool(t, srv, "ask", map[string]any{"question": "Which greeting?"})
	answerAs(t, srv, "Mia", "answer", "howdy")
	if len(k.typed()) != 1 || len(m.got()) != 0 {
		t.Errorf("typed %q, rows %+v", k.typed(), m.got())
	}
}

func TestALineTypedThroughTheReplicaThatHoldsTheLinkIsKeptOnce(t *testing.T) {
	k, m := &keyboard{}, &msgLog{}
	holder := askServer(t, msgDeps(&questions{}, k, m))
	near := askServer(t, msgDeps(&questions{}, farTerms{holder: holder.URL}, m))
	typeLine(t, near, "Mia", "over there")
	if got := m.got(); len(got) != 1 || got[0].By != "Mia" {
		t.Errorf("rows %+v", got)
	}
}
