package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// An answer is typed to the agent once, on the replica that holds the task's link or through it, and the log's copy of
// it is its one row, whichever replica the answer was given on.
func TestAnAnswerTypedToTheAgentShowsOnceInTheTasksRows(t *testing.T) {
	t.Parallel()
	c := newCrossRig(t)
	for name, at := range map[string]string{"the link's replica": "http://" + c.rep.addr, "the other replica": c.bURL} {
		answeredOnce(t, c, name, at)
	}
}

func answeredOnce(t *testing.T, c *crossRig, name, at string) {
	t.Helper()
	id := c.running("Fix the footer")
	tasks, db := c.tasks()
	ctx := context.Background()
	ask, err := db.AddAsk(ctx, domain.Ask{Task: id, Key: "ask-1", Kind: domain.AskQuestion, Text: "Which greeting?", Delivery: domain.AnswerDue})
	if err != nil {
		t.Fatal(err)
	}
	if code := answerAt(t, at+"/api/tasks/"+string(id)+"/asks/"+strconv.FormatInt(ask.ID, 10)+"/answer"); code != http.StatusOK {
		t.Fatalf("%s: the answer's status %d", name, code)
	}
	line := domain.AnswerPrefix(ask.ID) + " howdy"
	c.waitTyped(line)
	copied, _ := json.Marshal(domain.MessageData{Role: domain.RolePerson, Text: line, Source: domain.SourceTranscript, ID: "log-1"})
	if _, err := tasks.RecordTranscript(ctx, id, []domain.TranscriptRow{{Kind: domain.KindMessage, Data: copied}}); err != nil {
		t.Fatal(err)
	}
	rows, err := db.EventsAfter(ctx, id, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	if shown := messagesOf(rows, line); len(shown) != 1 || !shown[0].ByMoor() {
		t.Errorf("%s: the answer's rows %+v, want one: the log's copy, which reads as moor's", name, shown)
	}
}

// answerAt answers "howdy" as Mia at the answer address given, and gives the status.
func answerAt(t *testing.T, path string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, path, strings.NewReader(`{"answer":"howdy"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(userHeader, "Mia")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// messagesOf is the message rows whose text holds line.
func messagesOf(rows []domain.EventRow, line string) []domain.MessageData {
	var shown []domain.MessageData
	for _, r := range rows {
		var d domain.MessageData
		if r.Kind == domain.KindMessage && json.Unmarshal(r.Data, &d) == nil && strings.Contains(d.Text, line) {
			shown = append(shown, d)
		}
	}
	return shown
}
