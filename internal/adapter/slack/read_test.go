package slack_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

var (
	shopWeb = domain.Repo{Host: "github.com", Path: "oursky/shop-web"}
	shopAPI = domain.Repo{Host: "github.com", Path: "oursky/shop-api"}
	acmeAPI = domain.Repo{Host: "github.com", Path: "acme/shop-api"}
)

// repos is what moor's settings say: the allowed repositories and, by channel id, the ones a channel names.
type repos struct {
	allowed   []domain.Repo
	byChannel map[string][]domain.Repo
	// byDefault is the ones a channel names and marks their default.
	byDefault map[string][]domain.Repo
	// allowedErr and channelErr make the two questions fail.
	allowedErr, channelErr error

	mu    sync.Mutex
	asked []slack.ChannelRef
}

func (r *repos) Allowed(context.Context) ([]domain.Repo, error) { return r.allowed, r.allowedErr }

func (r *repos) InChannel(_ context.Context, c slack.ChannelRef) ([]domain.Repo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asked = append(r.asked, c)
	return r.byChannel[c.ID], r.channelErr
}

func (r *repos) DefaultsIn(_ context.Context, c slack.ChannelRef) ([]domain.Repo, error) {
	return r.byDefault[c.ID], r.channelErr
}

func (r *repos) channelsAsked() []slack.ChannelRef {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]slack.ChannelRef(nil), r.asked...)
}

func settings() *repos {
	return &repos{allowed: []domain.Repo{shopWeb, shopAPI, acmeAPI}, byChannel: map[string][]domain.Repo{shop: {shopWeb}}}
}

func readerOn(f *slacktest.Fake, r *repos) *slack.Reader {
	return &slack.Reader{
		API: f.API(), Token: func(context.Context) (string, error) { return slacktest.BotToken, nil },
		Repos: r,
	}
}

// callback is an events_api envelope of the app, as the fake and Slack build one, carrying event.
func callback(eventID string, event map[string]any) slack.Envelope {
	payload, _ := json.Marshal(map[string]any{
		"token": "x", "team_id": slacktest.Team, "api_app_id": slacktest.AppID, "type": "event_callback", "event_id": eventID, "event_time": 1,
		"event":          event,
		"authorizations": []any{map[string]any{"team_id": slacktest.Team, "user_id": slacktest.BotUserID, "is_bot": true, "is_enterprise_install": false}},
	})
	return slack.Envelope{ID: "envelope-" + eventID, Type: "events_api", Payload: payload}
}

const rootTS = "1800000000.000100"

// mentionOf is the app_mention of text, which a person wrote after the mention of the bot, in the channel #shop.
func mentionOf(text string) map[string]any {
	return map[string]any{"type": "app_mention", "user": kai, "text": "<@" + slacktest.BotUserID + "> " + text, "ts": rootTS, "channel": shop, "event_ts": rootTS}
}

func mustRead(t *testing.T, r *slack.Reader, env slack.Envelope) domain.Inbound {
	t.Helper()
	in, err := r.Read(context.Background(), env)
	if err != nil {
		t.Fatalf("Read = %v", err)
	}
	return in
}

func mustSaid(t *testing.T, r *slack.Reader, env slack.Envelope) domain.Said {
	t.Helper()
	in := mustRead(t, r, env)
	if in.Said == nil {
		t.Fatalf("Read gave no Said (ignored: %q), want one", in.Ignored)
	}
	return *in.Said
}

func TestAMentionIsReadIntoASaidWithItsKeys(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.AddUser(slacktest.User{ID: kai, Name: "kai", RealName: "Kai Chan", DisplayName: "Kai", Email: "kai@example.com"})
	r := settings()
	in := mustRead(t, readerOn(f, r), callback("Ev1", mentionOf("oursky/shop-web fix the login copy")))
	want := domain.Said{
		Thread: "T0FAKE/C0SHOP/" + rootTS, Ref: "C0SHOP/" + rootTS + "/" + rootTS, By: "kai@example.com", Name: "Kai",
		Who: kai, Text: "fix the login copy", Named: &shopWeb, Channel: []domain.Repo{shopWeb},
		URL: "https://fake-workspace.slack.com/archives/C0SHOP/p1800000000000100",
	}
	if in.Source != slack.Source || in.DeliveryID != "Ev1" || in.Event != "app_mention" || in.Ignored != "" || in.Pick != nil {
		t.Errorf("inbound %+v, want source slack, delivery Ev1, event app_mention, nothing ignored", in)
	}
	if !reflect.DeepEqual(in.Said, &want) {
		t.Errorf("said %+v, want %+v", in.Said, want)
	}
	if got := r.channelsAsked(); !reflect.DeepEqual(got, []slack.ChannelRef{{ID: shop, Name: "shop"}}) {
		t.Errorf("settings asked about channels %v, want #shop by id and name", got)
	}
}

func TestAMentionInAThreadIsKeyedByThePlaceTheThreadStartedAt(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ev := mentionOf("also the footer")
	ev["ts"], ev["thread_ts"] = "1800000000.000200", rootTS
	s := mustSaid(t, readerOn(f, settings()), callback("Ev2", ev))
	if s.Thread != "T0FAKE/C0SHOP/"+rootTS || s.Ref != "C0SHOP/"+rootTS+"/1800000000.000200" {
		t.Errorf("thread %q, ref %q, want the thread's root in the key and this message in the ref", s.Thread, s.Ref)
	}
	if want := "https://fake-workspace.slack.com/archives/C0SHOP/p1800000000000200?thread_ts=" + rootTS + "&cid=C0SHOP"; s.URL != want {
		t.Errorf("url %q, want %q", s.URL, want)
	}
}

// In #shop, which names shop-web, the first word picks only shop-web; in #quiet, which names none, it picks among every
// allowed repository. A word that picks none stays part of the prompt.
func TestTheFirstWordNamesTheRepository(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.AddChannel(slacktest.Channel{ID: quiet, Name: "quiet"})
	cases := []struct {
		channel, text, rest string
		named               *domain.Repo
	}{
		{shop, "shop-web fix the copy", "fix the copy", &shopWeb},
		{shop, "oursky/shop-web fix the copy", "fix the copy", &shopWeb},
		{shop, "github.com/oursky/shop-web fix the copy", "fix the copy", &shopWeb},
		{shop, "SHOP-WEB, fix the copy", "fix the copy", &shopWeb},
		{shop, "shop-web", "", &shopWeb},
		{shop, "acme/shop-api fix it", "acme/shop-api fix it", nil},
		{shop, "fix the copy in shop-web", "fix the copy in shop-web", nil},
		{shop, "please fix it", "please fix it", nil},
		{shop, "", "", nil},
		{shop, "shop-web line one\nline two", "line one\nline two", &shopWeb},
		{quiet, "shop-api fix it", "shop-api fix it", nil},
		{quiet, "acme/shop-api fix it", "fix it", &acmeAPI},
		{quiet, "shop-web fix the copy", "fix the copy", &shopWeb},
	}
	for _, c := range cases {
		t.Run(c.channel+" "+c.text, func(t *testing.T) {
			t.Parallel()
			ev := mentionOf(c.text)
			ev["channel"] = c.channel
			s := mustSaid(t, readerOn(f, settings()), callback("Ev3", ev))
			if !reflect.DeepEqual(s.Named, c.named) || s.Text != c.rest {
				t.Errorf("named %v, text %q; want named %v, text %q", s.Named, s.Text, c.named, c.rest)
			}
		})
	}
}

func TestSlacksEscapesAreReadAndOnlyTheBotsMentionIsTakenOut(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ev := mentionOf("fix a &lt;b&gt; &amp; c and ask <@U0OTHER> to look")
	s := mustSaid(t, readerOn(f, settings()), callback("Ev4", ev))
	if want := "fix a <b> & c and ask <@U0OTHER> to look"; s.Text != want {
		t.Errorf("text %q, want %q", s.Text, want)
	}
}

// The allowed repositories are asked only in a channel that names none, where the first word picks among them.
func TestAnUnreadableSettingsListIsAnErrorNotAGuess(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.AddChannel(slacktest.Channel{ID: quiet, Name: "quiet"})
	for name, c := range map[string]struct {
		set     func(*repos)
		channel string
	}{
		"the allowed repositories":   {func(r *repos) { r.allowedErr = errors.New("the database is down") }, quiet},
		"the channel's repositories": {func(r *repos) { r.channelErr = errors.New("the database is down") }, shop},
	} {
		r := settings()
		c.set(r)
		ev := mentionOf("shop-web fix it")
		ev["channel"] = c.channel
		if _, err := readerOn(f, r).Read(context.Background(), callback("Ev5", ev)); err == nil {
			t.Errorf("Read gave no error with %s unreadable, want one so the line is not started on a guess", name)
		}
	}
}

func TestSomeoneMoorTakesNoRequestFromIsMarkedOnTheSaidNotDropped(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		setup func(*slacktest.Fake)
		user  string
		want  string
	}{
		{"a guest", func(f *slacktest.Fake) {
			f.AddUser(slacktest.User{ID: "U0G", Name: "g", Guest: true, Email: "g@x.com"})
		}, "U0G", "guest"},
		{"a single-channel guest", func(f *slacktest.Fake) {
			f.AddUser(slacktest.User{ID: "U0G", Name: "g", SingleChannelGuest: true, Email: "g@x.com"})
		}, "U0G", "guest"},
		{"a person from another workspace", func(f *slacktest.Fake) {
			f.AddUser(slacktest.User{ID: "U0G", Name: "g", Connect: true, Email: "g@x.com"})
		}, "U0G", "Slack Connect"},
		{"a Slack Connect channel", func(f *slacktest.Fake) { f.AddChannel(slacktest.Channel{ID: shop, Name: "shop", ExtShared: true}) }, kai, "Slack Connect"},
		{"an account with no email", func(f *slacktest.Fake) { f.AddUser(slacktest.User{ID: "U0G", Name: "g"}) }, "U0G", "no email"},
		{"a bot with no users:read.email scope", func(f *slacktest.Fake) { f.SetScopes("app_mentions:read", "users:read", "channels:read") }, kai, "no email"},
		{"a deactivated account", func(f *slacktest.Fake) {
			f.AddUser(slacktest.User{ID: "U0G", Name: "g", Email: "g@x.com", Deleted: true})
		}, "U0G", "deactivated"},
		{"an email Slack has not confirmed", func(f *slacktest.Fake) {
			f.AddUser(slacktest.User{ID: "U0G", Name: "g", Email: "g@x.com", EmailUnconfirmed: true})
		}, "U0G", "not confirmed"},
		{"an account Slack shows no is_email_confirmed for", func(f *slacktest.Fake) {
			f.AddUser(slacktest.User{ID: "U0G", Name: "g", Email: "g@x.com", NoEmailConfirmed: true})
		}, "U0G", "not confirmed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			c.setup(f)
			ev := mentionOf("shop-web fix it")
			ev["user"] = c.user
			r := settings()
			wantRefusedSaid(t, mustSaid(t, readerOn(f, r), callback("Ev6", ev)), c.want)
			if got := r.channelsAsked(); len(got) != 0 {
				t.Errorf("settings asked about %v for a refused line, want no question", got)
			}
		})
	}
}

func wantRefusedSaid(t *testing.T, s domain.Said, reason string) {
	t.Helper()
	if !strings.Contains(s.Refused, reason) {
		t.Errorf("Refused %q, want it to say %q", s.Refused, reason)
	}
	if s.By != "" || s.Named != nil || len(s.Channel) != 0 {
		t.Errorf("said %+v, want no person and no repository on a refused line", s)
	}
	if s.Thread == "" || s.Ref == "" || s.URL == "" || s.Name == "" {
		t.Errorf("said %+v, want the keys and name kept so the refusal can be answered in the thread", s)
	}
}

func TestADeliveryThatIsNotAMentionYieldsNothing(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.SetScopes(append(slacktest.DefaultScopes, "channels:history")...)
	botMsg := mentionOf("shop-web fix it")
	botMsg["bot_id"] = slacktest.BotID
	slash := slack.Envelope{ID: "envelope-s", Type: "slash_commands", Payload: json.RawMessage(`{"command":"/moor"}`)}
	cases := []struct {
		name string
		env  slack.Envelope
	}{
		{"a mention by the bot itself", callback("Ev7", func() map[string]any { e := mentionOf("x"); e["user"] = slacktest.BotUserID; return e }())},
		{"a mention that carries a bot id", callback("Ev8", botMsg)},
		{"a message edited", callback("Ev9", map[string]any{"type": "message", "subtype": "message_changed", "hidden": true, "channel": shop, "ts": rootTS, "message": map[string]any{"user": kai, "text": "<@" + slacktest.BotUserID + "> edited", "ts": rootTS}})},
		{"a plain message", callback("Ev10", map[string]any{"type": "message", "user": kai, "text": "hello", "ts": rootTS, "channel": shop})},
		{"a message the bot sent", callback("Ev11", map[string]any{"type": "message", "subtype": "bot_message", "bot_id": slacktest.BotID, "text": "done", "ts": rootTS, "channel": shop})},
		{"a slash command", slash},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := mustRead(t, readerOn(f, settings()), c.env)
			if in.Said != nil || in.Pick != nil || !strings.HasPrefix(in.Ignored, "ignored: ") {
				t.Errorf("inbound %+v, want no Said, no Pick and an ignored reason", in)
			}
		})
	}
}

// reads runs the socket and the reader against the fake, and gives each envelope's reading as it comes.
func reads(t *testing.T, f *slacktest.Fake, r *slack.Reader) <-chan domain.Inbound {
	t.Helper()
	out := make(chan domain.Inbound, 16)
	run(t, socketOn(f, &waits{}, func(ctx context.Context, env slack.Envelope) error {
		in, err := r.Read(ctx, env)
		if err != nil {
			t.Errorf("Read %s: %v", env.ID, err)
			return nil
		}
		out <- in
		return nil
	}))
	if !f.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	return out
}

func TestTheSameEventDeliveredTwiceIsTheSameSaidWithTheSameKey(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.SetResendAfter(0)
	out := reads(t, f, readerOn(f, settings()))
	first, _ := f.SendMention(slacktest.Mention{Channel: shop, User: kai, Text: "shop-web fix it", EventID: "EvDUP"})
	second, _ := f.SendMention(slacktest.Mention{Channel: shop, User: kai, Text: "shop-web fix it", EventID: "EvDUP"})
	if first.EnvelopeID == second.EnvelopeID {
		t.Fatal("the fake sent one envelope twice, want a second envelope for the same event")
	}
	a, b := nextOf(t, out), nextOf(t, out)
	if a.DeliveryID != "EvDUP" || !reflect.DeepEqual(a, b) {
		t.Errorf("first %+v, second %+v, want the same Said under the key EvDUP", a, b)
	}
	eventually(t, "both envelopes acked", func() bool { return len(f.Acks()) == 2 })
}

func TestAnEditedMentionAndAPlainMessageYieldNothing(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.SetScopes(append(slacktest.DefaultScopes, "channels:history")...)
	f.SetResendAfter(0)
	out := reads(t, f, readerOn(f, settings()))
	sent, _ := f.SendMention(slacktest.Mention{Channel: shop, User: kai, Text: "shop-web fix it"})
	if in := nextOf(t, out); in.Said == nil {
		t.Fatalf("the mention was ignored: %q", in.Ignored)
	}
	_, _ = f.SendMessage(slacktest.UserMessage{Channel: shop, User: kai, Text: "hello"})
	_, _ = f.SendEdit(shop, sent.TS, "<@"+slacktest.BotUserID+"> shop-web fix it differently")
	for range 2 {
		if in := nextOf(t, out); in.Said != nil || in.Pick != nil || in.Ignored == "" {
			t.Errorf("inbound %+v, want nothing but an ignored reason", in)
		}
	}
}

func TestAPressOfTheRepositoryButtonIsAPickKeyedByTheThread(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.SetResendAfter(0)
	out := reads(t, f, readerOn(f, settings()))
	root, _ := f.SendMention(slacktest.Mention{Channel: shop, User: kai, Text: "fix it"})
	reply, _ := f.SendMention(slacktest.Mention{Channel: shop, User: kai, Text: "again", ThreadTS: root.TS})
	nextOf(t, out)
	nextOf(t, out)
	press := slacktest.Press{User: kai, Channel: shop, ActionID: slack.PickAction, Value: "github.com/oursky/shop-web"}
	press.MessageTS = root.TS
	rootPress, _ := f.PressButton(press)
	press.MessageTS = reply.TS
	threadPress, _ := f.PressButton(press)
	a, b := nextOf(t, out), nextOf(t, out)
	want := domain.Pick{Thread: "T0FAKE/C0SHOP/" + root.TS, By: "kai@example.com", Who: kai, Repo: shopWeb}
	for _, in := range []domain.Inbound{a, b} {
		if in.Source != slack.Source || in.Event != "block_actions" || in.Pick == nil || !reflect.DeepEqual(*in.Pick, want) || in.Said != nil {
			t.Errorf("inbound %+v, want the pick %+v of the thread that began at the mention", in, want)
		}
	}
	if a.DeliveryID == b.DeliveryID || !strings.HasPrefix(a.DeliveryID, "pick:") {
		t.Errorf("delivery ids %q and %q, want one per press, each a pick: key", a.DeliveryID, b.DeliveryID)
	}
	if err := f.Redeliver(rootPress.EnvelopeID); err != nil {
		t.Fatal(err)
	}
	if again := nextOf(t, out); again.DeliveryID != a.DeliveryID || !reflect.DeepEqual(again.Pick, a.Pick) {
		t.Errorf("a press delivered again read as %+v, want the same pick under the same key as %+v", again, a)
	}
	_ = threadPress
}

func TestAPressByAGuestOrOfAnotherButtonIsNotAPersonsPick(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.AddUser(slacktest.User{ID: "U0G", Name: "g", Guest: true, Email: "g@x.com"})
	f.SetResendAfter(0)
	out := reads(t, f, readerOn(f, settings()))
	root, _ := f.SendMention(slacktest.Mention{Channel: shop, User: kai, Text: "fix it"})
	nextOf(t, out)
	_, _ = f.PressButton(slacktest.Press{User: "U0G", Channel: shop, MessageTS: root.TS, ActionID: slack.PickAction, Value: "github.com/oursky/shop-web"})
	_, _ = f.PressButton(slacktest.Press{User: kai, Channel: shop, MessageTS: root.TS, ActionID: "other", Value: "x"})
	guest, other := nextOf(t, out), nextOf(t, out)
	if guest.Pick == nil || guest.Pick.By != "" {
		t.Errorf("a guest's press read as %+v, want a pick with no person, which no starter equals", guest)
	}
	if other.Pick != nil || !strings.HasPrefix(other.Ignored, "ignored: ") {
		t.Errorf("another button read as %+v, want it ignored", other)
	}
}

func TestAPressOfAnAppInstalledAcrossAnOrganisationTakesTheWorkspaceFromThePerson(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	payload := `{"type":"block_actions","trigger_id":"1.2","team":null,"user":{"id":"U0KAI","team_id":"T0FAKE"},"container":{"message_ts":"1.1","channel_id":"C0SHOP"},"actions":[{"action_id":"pick_repo","value":"oursky/shop-web"}]}`
	in := mustRead(t, readerOn(f, settings()), slack.Envelope{ID: "e", Type: "interactive", Payload: json.RawMessage(payload)})
	if in.Pick == nil || in.Pick.Thread != "T0FAKE/C0SHOP/1.1" {
		t.Errorf("read %+v, want the pick of thread T0FAKE/C0SHOP/1.1", in)
	}
}

func TestAMalformedDeliveryIsAnErrorAtTheBoundary(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	noEvent := callback("", mentionOf("x"))
	noChannel := mentionOf("x")
	delete(noChannel, "channel")
	badPick := slack.Envelope{ID: "e", Type: "interactive", Payload: json.RawMessage(`{"type":"block_actions","trigger_id":"1.2","team":{"id":"T0FAKE"},"user":{"id":"U0KAI"},"container":{"message_ts":"1.1","channel_id":"C0SHOP"},"actions":[{"action_id":"pick_repo","value":"not a repo"}]}`)}
	for name, env := range map[string]slack.Envelope{
		"an event with no id":       noEvent,
		"a mention with no channel": callback("Ev12", noChannel),
		"not JSON":                  {ID: "e", Type: "events_api", Payload: json.RawMessage("nope")},
		"a pick of no repository":   badPick,
	} {
		if _, err := readerOn(f, settings()).Read(context.Background(), env); err == nil {
			t.Errorf("%s: Read gave no error, want one", name)
		}
	}
}

func TestALookupThatFailsIsAnErrorNotARefusal(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.FailOnce("users.info", "internal_error")
	if in, err := readerOn(f, settings()).Read(context.Background(), callback("Ev13", mentionOf("shop-web x"))); err == nil {
		t.Errorf("Read = %+v, want an error when Slack could not say who wrote the line", in)
	}
	f.FailOnce("conversations.info", "internal_error")
	if in, err := readerOn(f, settings()).Read(context.Background(), callback("Ev14", mentionOf("shop-web x"))); err == nil {
		t.Errorf("Read = %+v, want an error when Slack could not say what the channel is", in)
	}
}

func TestAMissingBotTokenIsAnErrorAPersonCanRead(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	r := readerOn(f, settings())
	r.Token = func(context.Context) (string, error) { return "", domain.ErrNotFound }
	_, err := r.Read(context.Background(), callback("Ev15", mentionOf("x")))
	if err == nil || domain.SourceReason(err) != "there is no bot token" {
		t.Errorf("Read = %v (reason %q), want the reason %q", err, domain.SourceReason(err), "there is no bot token")
	}
}

// nextOf waits for the next reading, and fails the test when none comes.
func nextOf(t *testing.T, out <-chan domain.Inbound) domain.Inbound {
	t.Helper()
	select {
	case in := <-out:
		return in
	case <-time.After(5 * time.Second):
		t.Fatal("no envelope was read")
		return domain.Inbound{}
	}
}
