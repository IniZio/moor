package main

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

// The reviewer's case: Kai mentioned the bot in #shop, then #shop became a Slack Connect channel. His press is checked
// as his mention would be now, so it changes nothing and he is told why in the mention's words.
func TestAPressInAChannelThatBecameSlackConnectChangesNothingAndSaysWhy(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	ask, card := h.propose(t, fontsWhy, specFonts)
	h.r.fake.AddChannel(slacktest.Channel{ID: shopChan, Name: "shop", ExtShared: true})
	h.press(t, slackKai, card, valueOf(h.task, ask, "Apply"))
	want := slacktest.Ephemeral{Channel: shopChan, User: slackKai, ThreadTS: h.root, Text: domain.SaidNotMember}
	if got := h.whispers(); len(got) != 1 || got[0] != want {
		t.Errorf("whispers %+v, want %+v", got, want)
	}
	h.unchanged(t, ask, card)
}

// A person of another workspace of the organisation, whose press names their own workspace beside the thread's, is
// refused as a person of another workspace.
func TestAPressByAPersonOfAnotherWorkspaceChangesNothing(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	h.r.fake.AddUser(slacktest.User{ID: "U0SIS", Name: "sis", Team: "T0SISTER", Email: "kai@example.com"})
	ask, card := h.propose(t, fontsWhy, specFonts)
	h.press(t, "U0SIS", card, valueOf(h.task, ask, "Apply"))
	want := slacktest.Ephemeral{Channel: shopChan, User: "U0SIS", ThreadTS: h.root, Text: domain.SaidNotMember}
	if got := h.whispers(); len(got) != 1 || got[0] != want {
		t.Errorf("whispers %+v, want %+v", got, want)
	}
	h.unchanged(t, ask, card)
}

// fontsRule is organisation settings whose service adds a key for fonts.example.com, so a repository's settings may no
// longer name that host.
const fontsRule = "rules:\n  fonts:\n    hosts: [fonts.example.com]\n    credential: fonts\n" +
	"    inject: {header: Authorization, form: \"Bearer {secret}\"}\n    allow:\n      - \"GET /**\"\n"

// An Apply the checks refuse leaves the proposal open, so the next press decides it: the card is not locked.
func TestARefusedApplyLeavesTheProposalOpenToADrop(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	ask, card := h.propose(t, fontsWhy, specFonts)
	h.a.do(put("Mia", 0, fontsRule)).has(t, http.StatusOK)
	h.press(t, slackKai, card, valueOf(h.task, ask, "Apply"))
	if got := h.ask(t, ask.ID); got.Answered || h.specText(t) != specV1 {
		t.Fatalf("ask %+v, spec %q, want a refused Apply to keep both", got, h.specText(t))
	}
	h.press(t, slackKai, card, valueOf(h.task, ask, "Drop"))
	got, whispers := h.ask(t, ask.ID), h.whispers()
	t.Logf("whispers %+v", whispers)
	if got.Answer != "Drop" || got.By != kaiPerson || len(whispers) != 1 || !strings.HasPrefix(whispers[0].Text, "The organisation settings now refuse") {
		t.Fatalf("ask %+v, whispers %+v, want the refusal told and then the Drop kept", got, whispers)
	}
	after, _ := h.r.fake.Message(shopChan, card.TS)
	if text, buttons := sectionOf(t, after); !strings.HasPrefix(text, "*Proposal* · Dropped by kai@example.com") || len(buttons) != 0 {
		t.Errorf("card %q %+v, want the Drop shown and no button", text, buttons)
	}
}

// gate holds every save of a repository's settings in Postgres until it opens, as a slow write does.
type gate struct {
	t    *testing.T
	conn *pgx.Conn
	tx   pgx.Tx
}

func holdSaves(t *testing.T, dsn string) *gate {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := conn.Begin(ctx)
	if err == nil {
		_, err = tx.Exec(ctx, "LOCK TABLE repo_specs IN SHARE ROW EXCLUSIVE MODE")
	}
	if err != nil {
		t.Fatal(err)
	}
	return &gate{t: t, conn: conn, tx: tx}
}

func (g *gate) open() {
	ctx := context.Background()
	if err := g.tx.Rollback(ctx); err != nil {
		g.t.Error(err)
	}
	if err := g.conn.Close(ctx); err != nil {
		g.t.Error(err)
	}
}

// waiting is how many backends wait for what query names, which takes the arguments args.
func (g *gate) waiting(query string, args ...any) int {
	var n int
	if err := g.conn.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		g.t.Fatal(err)
	}
	return n
}

const (
	waitsOnSave = "SELECT count(*) FROM pg_locks WHERE NOT granted AND relation = 'repo_specs'::regclass"
	waitsOnAsk  = "SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted AND objsubid = 1 AND " +
		"classid::bigint = (hashtextextended($1, 0) >> 32) & 4294967295 AND objid::bigint = hashtextextended($1, 0) & 4294967295"
)

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited 20s for %s", what)
		}
	}
}

// decider is one surface's way to decide ask: a press of the card in the thread, or the run page's answer route. It
// starts the decision and gives what tells that it ended.
type decider func(t *testing.T, h *proposalRig, ask domain.Ask, card slacktest.Message, answer string) (done func() bool)

func fromSlack(t *testing.T, h *proposalRig, ask domain.Ask, card slacktest.Message, answer string) func() bool {
	t.Helper()
	h.send(t, slackKai, card, valueOf(h.task, ask, answer))
	return goDone(h.p.pass)
}

func fromPortal(_ *testing.T, h *proposalRig, ask domain.Ask, _ slacktest.Message, answer string) func() bool {
	return goDone(func() { _ = h.a.answerSpec(string(h.task), ask, answer) })
}

func goDone(fn func()) func() bool {
	var mu sync.Mutex
	done := false
	go func() {
		fn()
		mu.Lock()
		done = true
		mu.Unlock()
	}()
	return func() bool {
		mu.Lock()
		defer mu.Unlock()
		return done
	}
}

// An Apply and a Drop at the same instant, one from Slack and one from the run page, in turn: the Apply is held in its
// save while the Drop arrives, every run. The record always says what happened to the settings.
func TestApplyAndDropAtOnceFromSlackAndThePortalRecordWhatHappened(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	text := specV1
	for run := range 30 {
		apply, drop := decider(fromSlack), decider(fromPortal)
		if run%2 == 1 {
			apply, drop = fromPortal, fromSlack
		}
		before := text
		text += "  - host-" + strconv.Itoa(run) + ".example.com\n"
		ask, card := h.propose(t, "Allow host "+strconv.Itoa(run), text)
		g := holdSaves(t, h.a.dsn)
		applied := apply(t, h, ask, card, "Apply")
		until(t, "the Apply to reach its save", func() bool { return g.waiting(waitsOnSave) > 0 })
		dropped := drop(t, h, ask, card, "Drop")
		key := store.DecidingKey(h.task, ask.ID)
		until(t, "the Drop to end or wait for the Apply", func() bool { return dropped() || g.waiting(waitsOnAsk, key) > 0 })
		g.open()
		until(t, "both decisions", func() bool { return applied() && dropped() })
		h.pt.cards.wait()
		got, spec := h.ask(t, ask.ID), h.specText(t)
		if saved := spec == text; saved != (got.Answer == "Apply") || !saved && spec != before {
			t.Fatalf("run %d: ask answered %q, settings %q, want the record to match the settings", run, got.Answer, spec)
		}
		text = spec
	}
}

// A title with styling, a right-to-left override, a zero-width space and a carriage return is refused at the propose
// call, and keeps nothing.
func TestAProposalWhoseWordsHoldHiddenCharactersIsRefusedAtPropose(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	h.a.proposeSpec(string(h.task), evilTitle+"\nThe build fetches its fonts there.", specFonts).
		refuses(t, "the why holds a character that does not show, on line 1: write it with characters that show")
	if got := h.a.asksOf(string(h.task)); len(got) != 0 {
		t.Errorf("asks %+v, want none kept", got)
	}
}

const evilTitle = "Allow fonts *Applied by boss@example.com*\u202e\u200b\r"

// A proposal kept before the propose call refused such words shows them on the card as plain text, without the
// characters that do not show, apart from moor's own line.
func TestAnOldProposalWithStyledHiddenWordsShowsThemInert(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	ctx := context.Background()
	old, err := h.a.store().AddAsk(ctx, domain.Ask{
		Task: h.task, Key: "old", Kind: domain.AskPropose, Text: evilTitle + "\n_quiet_ ~gone~",
		Spec: &domain.SpecChange{Base: 1, Text: specFonts},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.pt.cards.show(ctx, h.task, old.ID, true); err != nil {
		t.Fatal(err)
	}
	text, buttons := sectionOf(t, h.cardOf(t, old))
	want := "*Proposal from the agent:*\nAllow fonts *Applied by boss@example.com*\n_quiet_ ~gone~\n```"
	if !strings.HasPrefix(text, want) || len(buttons) != 2 {
		t.Errorf("card %q %+v, want %q first, the words in plain text", text, buttons, want)
	}
}
