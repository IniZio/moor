package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/IniZio/moor/internal/domain"
)

// PickAction is the action id of the button that picks a repository for a thread that asked which: its value is the
// repository as host/owner/name, which domain.Repo prints.
const PickAction = "pick_repo"

// What Read says it set aside.
const (
	typeEventCallback = "event_callback"
	typeAppMention    = "app_mention"
	typeEventsAPI     = "events_api"
	typeInteractive   = "interactive"
	typeBlockActions  = "block_actions"
)

// The owner's answers to how Slack reaches moor, each in one place so another answer is a one-line change. The fourth,
// who may add a line to a thread's task, is domain.RouteSaid's.
const (
	// takesPrivateChannels: a private channel the bot was invited to takes requests as a public one does. Inviting the
	// bot is the consent.
	takesPrivateChannels = true
	// firstWordNamesRepo: the first word after the mention names the repository when it names an allowed one, and
	// otherwise stays part of the prompt.
	firstWordNamesRepo = true
)

// heard tells whether moor reads an event of this type. Only mentions of the bot are read, so a line in a task's thread
// reaches the task only when it mentions the bot: moor never reads a channel's other messages.
func heard(eventType string) bool { return eventType == typeAppMention }

// ChannelRef names a channel as Slack does, by id and by name without the #.
type ChannelRef struct{ ID, Name string }

// Repos is what the reader asks of moor's settings to fill a Said: the repositories the organisation allows, and the
// ones whose repository settings name a channel, by its id or by #name.
type Repos interface {
	Allowed(ctx context.Context) ([]domain.Repo, error)
	InChannel(ctx context.Context, c ChannelRef) ([]domain.Repo, error)
	// DefaultsIn are the repositories whose slack key names the channel and marks it their default.
	DefaultsIn(ctx context.Context, c ChannelRef) ([]domain.Repo, error)
}

// Reader turns what Slack sends into the domain's records. Token reads the bot token, which looks people and channels
// up and gives the workspace's address, which makes a message's link. Log is where it warns, nil for the default.
type Reader struct {
	API   string
	HTTP  *http.Client
	Token func(ctx context.Context) (string, error)
	Repos Repos
	Log   *slog.Logger
	// Held, when set, is told the scopes the bot token holds, as each lookup's answer says them.
	Held func(ctx context.Context, scopes []string)
	// site is the workspace's address, read once.
	site workspace
}

// Read reads an envelope into an Inbound: a Said for a mention of the bot, a Pick for a press of the repository
// button, and for anything else a delivery with Ignored saying why. A delivery that Slack's own documentation says
// cannot look as it does, or a lookup that failed, is an error: no line is guessed at, so the caller decides whether
// to say so. Two deliveries of one event read the same, with the same DeliveryID, which is Key's.
func (r *Reader) Read(ctx context.Context, env Envelope) (domain.Inbound, error) {
	in, err := r.read(ctx, env)
	in.DeliveryID = Key(env)
	return in, err
}

// Key is the delivery key of an envelope, read with no lookup, so it can be stored before anything else is asked: the
// event id of an event, which every resend of it carries in a new envelope, the trigger of a button press, and the
// envelope's own id for anything else.
func Key(env Envelope) string {
	var k struct {
		EventID   string `json:"event_id"`
		Type      string `json:"type"`
		TriggerID string `json:"trigger_id"`
	}
	if json.Unmarshal(env.Payload, &k) != nil {
		return env.ID
	}
	switch {
	case env.Type == typeEventsAPI && k.EventID != "":
		return k.EventID
	case env.Type == typeInteractive && k.Type == typeBlockActions && k.TriggerID != "":
		return "pick:" + k.TriggerID
	}
	return env.ID
}

func (r *Reader) read(ctx context.Context, env Envelope) (domain.Inbound, error) {
	if in, skip := Ignored(env); skip {
		return in, nil
	}
	if env.Type == typeInteractive {
		return r.readPress(ctx, env)
	}
	return r.readEvent(ctx, env)
}

// Ignored is the delivery moor sets aside on what the envelope alone shows, with no lookup, and false for any other.
func Ignored(env Envelope) (domain.Inbound, bool) {
	switch env.Type {
	case typeEventsAPI:
		var cb callback
		if json.Unmarshal(env.Payload, &cb) != nil {
			return domain.Inbound{}, false
		}
		return cb.ignored(env.ID)
	case typeInteractive:
		var p press
		if json.Unmarshal(env.Payload, &p) != nil {
			return domain.Inbound{}, false
		}
		return p.ignored(env.ID)
	}
	return ignored(env.ID, env.Type, "a "+env.Type+" message, which moor does not read"), true
}

func ignored(id, event, why string) domain.Inbound {
	return domain.Inbound{Source: Source, DeliveryID: id, Event: event, Ignored: "ignored: " + why}
}

// callback is the Events API's wrapper of an event, and the event inside it, as far as moor reads them.
type callback struct {
	Type           string          `json:"type"`
	TeamID         string          `json:"team_id"`
	EventID        string          `json:"event_id"`
	ExtShared      bool            `json:"is_ext_shared_channel"`
	Event          event           `json:"event"`
	Authorizations []authorization `json:"authorizations"`
}

type event struct {
	Type     string `json:"type"`
	User     string `json:"user"`
	BotID    string `json:"bot_id"`
	Text     string `json:"text"`
	TS       string `json:"ts"`
	ThreadTS string `json:"thread_ts"`
	Channel  string `json:"channel"`
}

type authorization struct {
	UserID string `json:"user_id"`
	IsBot  bool   `json:"is_bot"`
}

// bots are the user ids the app's own bot has in the workspace.
func (c callback) bots() []string {
	var ids []string
	for _, a := range c.Authorizations {
		if a.IsBot && a.UserID != "" {
			ids = append(ids, a.UserID)
		}
	}
	return ids
}

func (c callback) ignored(id string) (domain.Inbound, bool) {
	switch {
	case c.Type != typeEventCallback || !heard(c.Event.Type):
		return ignored(id, c.Event.Type, "a "+c.Type+" "+c.Event.Type+" event, and only mentions of the bot are read"), true
	case c.Event.BotID != "" || slices.Contains(c.bots(), c.Event.User):
		return ignored(cmpOr(c.EventID, id), c.Event.Type, "a mention written by a bot"), true
	}
	return domain.Inbound{}, false
}

// checked refuses a mention that lacks what the app_mention page shows every one has.
func (c callback) checked() error {
	switch {
	case c.EventID == "" || c.TeamID == "":
		return errors.New("an event_callback with no event_id or team_id")
	case c.Event.User == "" || c.Event.Channel == "" || c.Event.TS == "":
		return fmt.Errorf("an app_mention %s with no user, channel or ts", c.EventID)
	case len(c.bots()) == 0:
		return fmt.Errorf("an app_mention %s that names no bot among its authorizations", c.EventID)
	}
	return nil
}

func (r *Reader) readEvent(ctx context.Context, env Envelope) (domain.Inbound, error) {
	var cb callback
	if err := json.Unmarshal(env.Payload, &cb); err != nil {
		return domain.Inbound{}, fmt.Errorf("read an events_api payload: %w", err)
	}
	if err := cb.checked(); err != nil {
		return domain.Inbound{}, fmt.Errorf("read an events_api payload: %w", err)
	}
	said, err := r.said(ctx, cb)
	if err != nil {
		return domain.Inbound{}, err
	}
	return domain.Inbound{Source: Source, DeliveryID: cb.EventID, Event: cb.Event.Type, Said: &said}, nil
}

// said reads a mention, which a person wrote, into what the route needs. It asks Slack who wrote it and where, and the
// settings which repositories apply only for a writer moor takes requests from.
func (r *Reader) said(ctx context.Context, cb callback) (domain.Said, error) {
	ev := cb.Event
	root := cmpOr(ev.ThreadTS, ev.TS)
	s := domain.Said{Thread: cb.TeamID + "/" + ev.Channel + "/" + root, Ref: ev.Channel + "/" + root + "/" + ev.TS}
	api, err := r.api(ctx)
	if err != nil {
		return s, err
	}
	s.URL = r.link(ctx, api, cb.TeamID, ev, root)
	who, err := api.account(ctx, ev.User)
	if err != nil {
		return s, err
	}
	ch, err := api.channel(ctx, ev.Channel)
	if err != nil {
		return s, err
	}
	s.Name, s.Who = who.name, ev.User
	if s.Refused = refusal(who, ch, cb.ExtShared); s.Refused != "" {
		return s, nil
	}
	s.By, s.Text = who.person, mentionless(ev.Text, cb.bots())
	ref := ChannelRef{ID: ch.id, Name: ch.name}
	if s.Channel, err = r.Repos.InChannel(ctx, ref); err != nil {
		return s, fmt.Errorf("read the repositories of channel %s: %w", ch.id, err)
	}
	if s.Default, err = r.Repos.DefaultsIn(ctx, ref); err != nil {
		return s, fmt.Errorf("read the default repository of channel %s: %w", ch.id, err)
	}
	if firstWordNamesRepo {
		among, err := r.firstWordPicksAmong(ctx, s.Channel)
		if err != nil {
			return s, err
		}
		s.Named, s.Text = nameRepo(s.Text, among)
	}
	return s, nil
}

// firstWordPicksAmong is the owner's answer to what the first word may pick: the channel's repositories when it names
// any, and else every allowed repository.
func (r *Reader) firstWordPicksAmong(ctx context.Context, channel []domain.Repo) ([]domain.Repo, error) {
	if len(channel) > 0 {
		return channel, nil
	}
	allowed, err := r.Repos.Allowed(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the allowed repositories: %w", err)
	}
	return allowed, nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// refusal is why moor takes no request from this person here, or empty when it takes it.
func refusal(who account, ch channelInfo, wrapperShared bool) string {
	switch {
	case ch.shared || wrapperShared:
		return "a Slack Connect channel or a person from another workspace"
	case ch.private && !takesPrivateChannels:
		return "a private channel"
	}
	return who.refused()
}

// refused is the owner's answer to whose email counts: a workspace member, no guest, not deactivated, with an email
// Slack marks confirmed. Slack's user page does not say when is_email_confirmed is left out, so absent is unconfirmed.
func (a account) refused() string {
	switch {
	case a.stranger:
		return "a Slack Connect channel or a person from another workspace"
	case a.guest:
		return "a guest account"
	case a.deleted:
		return "a deactivated account"
	case a.person == "":
		return "an account with no email"
	case !a.confirmed:
		return "an email Slack has not confirmed"
	}
	return ""
}

// mentionless is the text without the bot's mentions, with Slack's three escapes read. The mentions come out first, so
// a written < cannot be taken for the start of one.
func mentionless(text string, bots []string) string {
	for _, id := range bots {
		text = regexp.MustCompile(`<@`+regexp.QuoteMeta(id)+`(\|[^>]*)?>`).ReplaceAllString(text, "")
	}
	return strings.TrimSpace(strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&").Replace(text))
}

// nameRepo takes the repository the first word names off the text: a bare name, owner/name or host/owner/name, in any
// case, that exactly one allowed repository has. A word that names none, or a name two repositories share, stays in the
// text, so the prompt is not changed by a guess.
func nameRepo(text string, allowed []domain.Repo) (*domain.Repo, string) {
	i := strings.IndexFunc(text, unicode.IsSpace)
	if i < 0 {
		i = len(text)
	}
	word := strings.TrimRight(text[:i], ",:")
	var hit []domain.Repo
	for _, repo := range allowed {
		if strings.EqualFold(word, repo.Name()) || strings.EqualFold(word, string(repo.Path)) || strings.EqualFold(word, repo.String()) {
			hit = append(hit, repo)
		}
	}
	if len(hit) != 1 {
		return nil, text
	}
	return &hit[0], strings.TrimSpace(text[i:])
}

// press is a block_actions payload as far as moor reads it.
type press struct {
	Type      string `json:"type"`
	TriggerID string `json:"trigger_id"`
	Team      *struct {
		ID string `json:"id"`
	} `json:"team"`
	User struct {
		ID     string `json:"id"`
		TeamID string `json:"team_id"`
	} `json:"user"`
	Container struct {
		MessageTS string `json:"message_ts"`
		ChannelID string `json:"channel_id"`
	} `json:"container"`
	Channel struct {
		ID string `json:"id"`
	} `json:"channel"`
	Message struct {
		ThreadTS string `json:"thread_ts"`
	} `json:"message"`
	Actions []action `json:"actions"`
}

type action struct {
	ActionID string `json:"action_id"`
	Value    string `json:"value"`
}

// team is the workspace: the app's own, or the presser's when the app is installed across an organisation.
func (p press) team() string {
	if p.Team != nil && p.Team.ID != "" {
		return p.Team.ID
	}
	return p.User.TeamID
}

func (p press) channel() string { return cmpOr(p.Channel.ID, p.Container.ChannelID) }

// isPick tells a pick button by the start of its action id, since Slack wants each action id of a block unique and the
// buttons of one card each add their place to it.
func isPick(a action) bool { return strings.HasPrefix(a.ActionID, PickAction) }

func (p press) ignored(id string) (domain.Inbound, bool) {
	switch {
	case p.Type != typeBlockActions:
		return ignored(id, p.Type, "a "+p.Type+" interaction, and only button presses are read"), true
	case !slices.ContainsFunc(p.Actions, isPick) && !slices.ContainsFunc(p.Actions, isDecide):
		return ignored("pick:"+p.TriggerID, p.Type, "a button that does not pick a repository"), true
	}
	return domain.Inbound{}, false
}

// checked refuses a press that lacks what the block_actions page shows every one has.
func (p press) checked() error {
	if p.TriggerID == "" || p.User.ID == "" || p.team() == "" || p.channel() == "" || p.Container.MessageTS == "" {
		return errors.New("a block_actions payload with no trigger, user, team, channel or message")
	}
	return nil
}

func (r *Reader) readPress(ctx context.Context, env Envelope) (domain.Inbound, error) {
	var p press
	if err := json.Unmarshal(env.Payload, &p); err != nil {
		return domain.Inbound{}, fmt.Errorf("read an interactive payload: %w", err)
	}
	i := slices.IndexFunc(p.Actions, isPick)
	if i < 0 {
		return ignored("pick:"+p.TriggerID, p.Type, "a button of a proposal, which its own reader reads"), nil
	}
	if err := p.checked(); err != nil {
		return domain.Inbound{}, fmt.Errorf("read an interactive payload: %w", err)
	}
	repo, err := domain.ParseRepo(p.Actions[i].Value)
	if err != nil {
		return domain.Inbound{}, fmt.Errorf("read a pick of %q: %w", p.Actions[i].Value, err)
	}
	api, err := r.api(ctx)
	if err != nil {
		return domain.Inbound{}, err
	}
	who, err := api.account(ctx, p.User.ID)
	if err != nil {
		return domain.Inbound{}, err
	}
	pick := domain.Pick{Thread: p.team() + "/" + p.channel() + "/" + cmpOr(p.Message.ThreadTS, p.Container.MessageTS), Who: p.User.ID, Repo: repo}
	if who.refused() == "" {
		pick.By = who.person
	}
	return domain.Inbound{Source: Source, DeliveryID: "pick:" + p.TriggerID, Event: p.Type, Pick: &pick}, nil
}

// lookups asks Slack, as the bot, about people and channels.
type lookups struct {
	apiClient
	token string
}

// api is the lookups, with the bot token read once for them.
func (r *Reader) api(ctx context.Context) (lookups, error) {
	token, err := r.Token(ctx)
	if errors.Is(err, domain.ErrNotFound) {
		return lookups{}, failed("there is no bot token", fmt.Errorf("the slack bot token: %w", err))
	}
	if err != nil {
		return lookups{}, fmt.Errorf("read the slack bot token: %w", err)
	}
	return lookups{apiClient{base: r.API, hc: r.HTTP, held: r.Held}, token}, nil
}

// account is a person as users.info shows them. Person is their email, empty when Slack shows none.
type account struct {
	person    domain.Person
	name      string
	guest     bool
	stranger  bool
	deleted   bool
	confirmed bool
}

func (l lookups) account(ctx context.Context, id string) (account, error) {
	var out struct {
		User struct {
			Name         string `json:"name"`
			RealName     string `json:"real_name"`
			Restricted   bool   `json:"is_restricted"`
			UltraRestric bool   `json:"is_ultra_restricted"`
			Stranger     bool   `json:"is_stranger"`
			Deleted      bool   `json:"deleted"`
			Confirmed    *bool  `json:"is_email_confirmed"`
			Profile      struct {
				Email       string `json:"email"`
				DisplayName string `json:"display_name"`
				RealName    string `json:"real_name"`
			} `json:"profile"`
		} `json:"user"`
	}
	if err := l.call(ctx, l.token, "users.info", url.Values{"user": {id}}, &out); err != nil {
		return account{}, lookupFailed(fmt.Errorf("look up user %s: %w", id, err))
	}
	u := out.User
	return account{
		person: domain.Person(u.Profile.Email), name: cmpOr(u.Profile.DisplayName, cmpOr(u.Profile.RealName, cmpOr(u.RealName, u.Name))),
		guest: u.Restricted || u.UltraRestric, stranger: u.Stranger, deleted: u.Deleted, confirmed: u.Confirmed != nil && *u.Confirmed,
	}, nil
}

// channelInfo is a channel as conversations.info shows it. Shared is true for a Slack Connect channel.
type channelInfo struct {
	id, name        string
	shared, private bool
}

func (l lookups) channel(ctx context.Context, id string) (channelInfo, error) {
	var out struct {
		Channel struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			IsExtShared bool   `json:"is_ext_shared"`
			IsPrivate   bool   `json:"is_private"`
		} `json:"channel"`
	}
	if err := l.call(ctx, l.token, "conversations.info", url.Values{"channel": {id}}, &out); err != nil {
		return channelInfo{}, lookupFailed(fmt.Errorf("look up channel %s: %w", id, err))
	}
	return channelInfo{id: id, name: out.Channel.Name, shared: out.Channel.IsExtShared, private: out.Channel.IsPrivate}, nil
}
