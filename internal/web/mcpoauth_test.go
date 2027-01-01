package web

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// agentSignIn also takes the access token "mia.agent", which the provider issued to mia's agent.
type agentSignIn struct{ fakeSignIn }

func (a agentSignIn) ResolveBearer(ctx context.Context, token string) (Signed, error) {
	if token != "mia.agent" {
		return Signed{}, domain.ErrSignedOut
	}
	return a.Resolve(ctx, "mia.session")
}

func (agentSignIn) Authority() (string, []string) {
	return "https://id.example.test", []string{"openid"}
}

func TestAnAgentSignedInAsAPersonAnswersAQuestionButDecidesNoProposal(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.running("11")
	g.asks.list = []domain.Ask{question(1, "Which greeting?", domain.AnswerDue), specProposal(2)}
	h, err := New(Config{InternalSecret: "s3cret", PublicURL: "https://portal.example.test"}, Deps{
		SignIn: agentSignIn{fakeSignIn{g: g}}, Tasks: fakeTasks{g: g}, TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{},
		Terms: g.kb, Asks: decidingAsks{g.asks}, Act: liveSteer{g: g},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := timedServer(t, h)
	for _, answer := range []string{"Apply", "Drop"} {
		text, isErr := asPerson(t, srv, "mia.agent", "ask_answer", map[string]any{"task": "11", "ask": 2, "answer": answer})
		if !isErr || text != decideElsewhere || g.asks.at(1).Answered {
			t.Errorf("%s of a proposal: error %v, %q, ask %+v", answer, isErr, text, g.asks.at(1))
		}
	}
	text, isErr := asPerson(t, srv, "mia.agent", "ask_answer", map[string]any{"task": "11", "ask": 1, "answer": "howdy"})
	if isErr || text != "ask 1 answered: howdy\nTyped to the agent.\n" || g.asks.at(0).By != "github.com/mia" {
		t.Errorf("a question: error %v, %q, ask %+v", isErr, text, g.asks.at(0))
	}
}
