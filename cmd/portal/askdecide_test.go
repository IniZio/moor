package main

import (
	"context"
	"net/http"
	"strconv"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAServiceTokenCannotDecideARepoSpecProposal(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	tok := r.as(ana).mint("nightly")
	ask := r.proposedSpec("21", "Allow fonts.example.com", specFonts)
	path := "/api/tasks/21/asks/" + strconv.FormatInt(ask.ID, 10) + "/answer"
	r.do(asService(http.MethodPost, path, tok, `{"answer":"Apply"}`)).has(t, http.StatusConflict, "a person decides a proposal")
	if _, err := r.store().LatestRepoSpec(context.Background(), domain.RepoSettings(shopWeb)); err == nil {
		t.Error("a service token applied a repo spec proposal")
	}
}

// The person's answer route takes no task token, so a task's agent cannot answer its own question or decide its own
// proposal there, whether the portal signs people in itself or a proxy in front names them.
func TestATasksOwnTokenAnswersNoAskOfItsTaskOnThePersonsRoute(t *testing.T) {
	t.Parallel()
	header, _ := accessApp(t)
	own := reachApp(t)
	for name, c := range map[string]struct {
		a    *app
		task string
	}{"behind a sign-in proxy": {header, "41"}, "with its own sign-in": {own.app, "21"}} {
		question := c.a.asked(c.task, "Which greeting?")
		proposal := c.a.proposedSpec(c.task, "Allow fonts.example.com", specFonts)
		for ask, answer := range map[int64]string{question.ID: "howdy", proposal.ID: domain.ApplyAnswer} {
			path := "/api/tasks/" + c.task + "/asks/" + strconv.FormatInt(ask, 10) + "/answer"
			c.a.do(asProxy(http.MethodPost, path, c.a.taskToken(c.task), `{"answer":"`+answer+`"}`)).has(t, http.StatusUnauthorized)
		}
		asks, err := c.a.store().Asks(context.Background(), domain.TaskID(c.task))
		if err != nil || len(asks) != 2 || !asks[0].Open() || !asks[1].Open() {
			t.Errorf("%s: asks %+v (%v), want both still open", name, asks, err)
		}
		if got := c.a.loadTask(c.task).State; got != domain.Waiting {
			t.Errorf("%s: the task is %s after the refused answers, want it still waiting", name, got)
		}
		if _, err := c.a.store().LatestRepoSpec(context.Background(), domain.RepoSettings(shopWeb)); err == nil {
			t.Errorf("%s: the task's own token applied its repo spec proposal", name)
		}
	}
}
