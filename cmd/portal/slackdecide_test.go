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
	t      *testing.T
	conn   *pgx.Conn
	tx     pgx.Tx
	opened bool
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
	g := &gate{t: t, conn: conn, tx: tx}
	t.Cleanup(g.open)
	return g
}

func (g *gate) open() {
	if g.opened {
		return
	}
	g.opened = true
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
	// Test databases are copies of one template, so each has a repo_specs of the same oid: count this database's alone.
	waitsOnSave = "SELECT count(*) FROM pg_locks WHERE NOT granted AND relation = 'repo_specs'::regclass AND database = (SELECT oid FROM pg_database WHERE datname = current_database())"
)

// toldDeciding fails the test unless the last whisper told the presser someone is deciding the proposal now.
func (h *proposalRig) toldDeciding(t *testing.T, run int) {
	t.Helper()
	if w := h.whispers(); len(w) == 0 || w[len(w)-1].Text != "Someone is deciding this now. Try again in a moment." {
		t.Fatalf("run %d: whispers %+v, want the Drop told someone is deciding", run, w)
	}
}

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
// save while the Drop arrives, every run. The Drop ends before the save is let go, and the record says the settings.
func TestApplyAndDropAtOnceFromSlackAndThePortalRecordWhatHappened(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	text := specV1
	for run := range 30 {
		apply, drop := decider(fromSlack), decider(fromPortal)
		if run%2 == 1 {
			apply, drop = fromPortal, fromSlack
		}
		text += "  - host-" + strconv.Itoa(run) + ".example.com\n"
		ask, card := h.propose(t, "Allow host "+strconv.Itoa(run), text)
		g := holdSaves(t, h.a.dsn)
		applied := apply(t, h, ask, card, "Apply")
		until(t, "the Apply to reach its save", func() bool { return g.waiting(waitsOnSave) > 0 })
		dropped := drop(t, h, ask, card, "Drop")
		until(t, "the Drop to end while the Apply is held", dropped)
		g.open()
		until(t, "both decisions", func() bool { return applied() && dropped() })
		h.pt.cards.wait()
		if run%2 == 1 {
			h.toldDeciding(t, run)
		}
		got, spec := h.ask(t, ask.ID), h.specText(t)
		if spec != text || got.Answer != "Apply" {
			t.Fatalf("run %d: ask answered %q, settings %q, want the record to match the settings", run, got.Answer, spec)
		}
		text = spec
	}
}

// ordinaryWords are words people write every day, each with a character that prints nothing or moves the cursor.
var ordinaryWords = []struct{ name, words string }{
	{"a ZWJ emoji", "Fonts for the \U0001f469\u200d\U0001f4bb team"},
	{"a family emoji", "For the \U0001f468\u200d\U0001f469\u200d\U0001f467\u200d\U0001f466 page"},
	{"the rainbow flag", "Pride banner \U0001f3f3\ufe0f\u200d\U0001f308"},
	{"CRLF", "Allow fonts\r\nThe build fetches them"},
	{"a soft hyphen", "Co\u00adoperate with the CDN"},
	{"a zero-width non-joiner", "Persian \u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645"},
	{"Japanese", "\u30d5\u30a9\u30f3\u30c8\u3092\u8a31\u53ef"},
	{"an em dash", "Allow fonts \u2014 the build needs them"},
	{"a tab", "Allow fonts\tnow"},
	{"naive", "A na\u00efve rule"},
}

// Each of them is accepted at the propose call, and shows on the card as written.
func TestAProposalInOrdinaryWordsIsAcceptedAndShowsWhole(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	text := specV1
	for i, w := range ordinaryWords {
		text += "  - words-" + strconv.Itoa(i) + ".example.com\n"
		ask := h.a.proposedSpec(string(h.task), "Allow "+w.name+"\n"+w.words, text)
		h.pt.cards.wait()
		if words, _ := sectionOf(t, h.cardOf(t, ask)); !strings.Contains(words, w.words) {
			t.Errorf("%s: card %q, want %q whole", w.name, words, w.words)
		}
	}
}

// A right-to-left override in a title shows on the card without it, the rest as written.
func TestATitleWithARightToLeftOverrideShowsWithoutIt(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	ask, card := h.propose(t, "Allow fonts from \u202emoc.elpmaxe\u202c now"+"\nThe build fetches its fonts there.", specFonts)
	if text, _ := sectionOf(t, card); !strings.Contains(text, "Allow fonts from moc.elpmaxe now\n") {
		t.Errorf("card of ask %d: %q, want the title without the override", ask.ID, text)
	}
}

// A reason past what a section holds is cut on the card, which still posts and links to moor.
func TestAReasonOfFiveThousandCharactersStillPostsItsCard(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	_, card := h.propose(t, "Allow fonts\n"+strings.Repeat("\u00e9", 5000), specFonts)
	text, buttons := sectionOf(t, card)
	if !strings.Contains(text, "(cut, read it whole in moor)") || !strings.Contains(text, slackPublic) || len(buttons) != 0 {
		t.Errorf("card %q %+v, want the words cut, the link to moor and no button", text, buttons)
	}
}
