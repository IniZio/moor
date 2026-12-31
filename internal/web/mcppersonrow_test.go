package web

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestALongRowIsCutWithTheCallThatReadsItAndRowGivesItWholeToBothTools(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.say(t, "11", domain.RoleAgent, strings.Repeat("é", 3136)+" THE END")
	g.setState("11", domain.Done)
	seq := lastSeqOf(g, "11")
	srv := g.toolPortal(t, nil)
	hint := fmt.Sprintf("… 1,144 more characters: task_read {\"task\":\"11\",\"row\":%d}\n", seq)
	for _, tool := range []string{"task_read", "task_wait"} {
		text, isErr := asPerson(t, srv, "mia.session", tool, map[string]any{"task": "11"})
		if isErr {
			t.Fatalf("%s: %q", tool, text)
		}
		textHas(t, tool, text, hint)
		textLacks(t, tool, text, "THE END")
	}
	text, isErr := asPerson(t, srv, "mia.session", "task_read", map[string]any{"task": "11", "row": seq})
	if isErr {
		t.Fatalf("row %d: %q", seq, text)
	}
	textHas(t, "the row", text, "\tmessage\tagent\n> "+strings.Repeat("é", 3136)+" THE END\n")
	textLacks(t, "the row", text, "more characters", "task 11 ")
}

func TestARowTheTaskDoesNotHaveIsRefusedInOneSentence(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	srv := g.toolPortal(t, nil)
	text, isErr := asPerson(t, srv, "mia.session", "task_read", map[string]any{"task": "11", "row": 9999})
	toolSaid(t, "a row it has not", text, isErr, true, "task 11 has no row 9999\n")
	text, isErr = asPerson(t, srv, "mia.session", "task_read", map[string]any{"task": "11", "row": -3})
	toolSaid(t, "a negative row", text, isErr, true, "row is a row number, such as 132\n")
}

func TestARowOfAToolCallGivesWhatTheCallWasGivenWhole(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	call := domain.ToolData{ID: "t1", Name: "Bash", Title: "make test", Detail: strings.Repeat("echo hi; ", 400) + "echo THE END", Status: domain.ToolCompleted}
	data, _ := json.Marshal(call)
	if _, err := g.svc.RecordTranscript(context.Background(), "11", []domain.TranscriptRow{{Kind: domain.KindTool, Data: data}}); err != nil {
		t.Fatal(err)
	}
	seq := lastSeqOf(g, "11")
	srv := g.toolPortal(t, nil)
	text, _ := asPerson(t, srv, "mia.session", "task_read", map[string]any{"task": "11", "row": seq})
	textHas(t, "the row", text, "\ttool\tBash completed\n> make test\n> "+call.Detail+"\n")
}

func TestTaskReadOffersRow(t *testing.T) {
	g := newPersonRig()
	list, err := agent(t, g.toolPortal(t, nil), "mia.session").ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if schema, _ := json.Marshal(tool.InputSchema); tool.Name == "task_read" {
			textHas(t, "task_read's inputs", string(schema), `"row"`)
		}
	}
}
