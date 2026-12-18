package web

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestConversationRowsDoNotChangeTheRunPageYet(t *testing.T) {
	task := taskIn("7", domain.Done)
	plain := new(script).setUp()
	with := new(script).setUp()
	with.add(min2(1, 0), domain.KindMessage, domain.MessageData{Role: domain.RolePerson, By: "Mia", Text: "SECRET-LINE", Source: domain.SourceTyped})
	with.add(min2(1, 0), domain.KindTool, domain.ToolData{ID: "c", Name: "Bash", Status: domain.ToolPending})
	with.add(min2(1, 0), domain.KindPlan, domain.PlanData{})
	a, b := buildRun(task, plain.rows, start.Add(min2(2, 0))), buildRun(task, with.rows, start.Add(min2(2, 0)))
	var ha, hb strings.Builder
	if err := runBody(a, "result").Render(context.Background(), &ha); err != nil {
		t.Fatal(err)
	}
	if err := runBody(b, "result").Render(context.Background(), &hb); err != nil {
		t.Fatal(err)
	}
	if ha.String() != hb.String() || strings.Contains(hb.String(), "SECRET-LINE") || strings.Contains(hb.String(), "&#34;role&#34;") {
		t.Error("the page changed or shows the row raw")
	}
}
