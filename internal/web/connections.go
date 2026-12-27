package web

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// keyRow is one row of the Connections table: a key stored apart, whose value is never drawn, or the GitHub App's id,
// which the settings document holds and the row shows in clear.
type keyRow struct {
	// Key is the secret's name, or for the App id its place in the settings document.
	Key  string
	Name string
	// Plain draws the name as words, as the GitHub App's fields are, rather than as a key's name.
	Plain bool
	Use   string
	// Unused marks a key no rule uses, whose Use says so.
	Unused bool
	// Why says what goes wrong without a missing value when no rule needs it.
	Why  string
	Chip domain.SecretChip
	// Doc marks the App id, whose Value is its text, empty when the document names no App.
	Doc   bool
	Value string
	// Open draws the row already taking a new value, as a link to set that key asks.
	Open bool
	// Called names the key in its controls' labels when the page words it apart from its Name, as Your keys does.
	Called string
	// Optional marks a key nothing needs until a person turns the service on, so it is no missing value while unset.
	Optional bool
	// Note is a sentence under the row, such as why Slack is not connected.
	Note string
	// Calm draws the note as plain words, not as a warning: nothing is wrong.
	Calm bool
}

func (k keyRow) setLabel() string {
	if k.Called != "" {
		return "Set " + k.Called
	}
	return "Set " + k.Name
}

func (k keyRow) valueLabel() string {
	if k.Called != "" {
		return "Value of " + k.Called
	}
	return "Value of " + k.Key
}

func (k keyRow) set() bool {
	if k.Doc {
		return k.Value != ""
	}
	return k.Chip.Set()
}

// appFieldUse says what each of the GitHub App's fields is for.
var appFieldUse = map[string]string{
	domain.FieldPrivateKey:    "Signs what tasks do as the App",
	domain.FieldWebhookSecret: "Proves that an event came from GitHub",
}

// appFieldWhy says why a missing App field matters. The settings mark the private key needed whether or not a rule names
// the App, so its reason is what the App cannot do, not that a rule needs it.
var appFieldWhy = map[string]string{
	domain.FieldPrivateKey:    "Tasks cannot act as the App without it",
	domain.FieldWebhookSecret: "GitHub events are refused without it",
}

var appFieldNames = map[string]string{domain.FieldPrivateKey: "Private key", domain.FieldWebhookSecret: "Webhook secret"}

// connectionsView is the Connections section: the GitHub App's rows, then every other key. Reach says what the App can
// reach and ReachURL where to change it; Adding draws the row that takes a new key at the top of the keys.
type connectionsView struct {
	secretsView
	App  []keyRow
	Keys []keyRow
	// Agent are the team's values of the agent keys, which only a task no person started uses.
	Agent    []keyRow
	Reach    string
	ReachURL string
	Adding   bool
	// Page is where the table sits, which an added key's row goes back to.
	Page string
	now  time.Time
}

// connectionLabels name the services the settings already know. Any other connection shows its own name.
var connectionLabels = map[string]string{"github": "GitHub", "anthropic": "Anthropic", "openai": "OpenAI", "xai": "xAI"}

func labelOf(id string) string {
	if l, ok := connectionLabels[id]; ok {
		return l
	}
	return id
}

// connectionChoices are the keys a rule may name: the GitHub App first, then each other connection once, by the part
// of its keys' names before the slash.
func connectionChoices(chips []domain.SecretChip, app domain.Credential, hasApp bool) []formChoice {
	ghID := "github"
	if hasApp {
		ghID = app.Name
	}
	out := []formChoice{{Value: ghID, Label: "GitHub"}}
	seen := map[string]bool{ghID: true}
	for _, c := range chips {
		id, _, _ := strings.Cut(c.Name, "/")
		if !seen[id] {
			seen[id] = true
			out = append(out, formChoice{Value: id, Label: labelOf(id)})
		}
	}
	return out
}

func (v connectionsView) canEdit() bool { return !v.ReadOnly }

// missing counts the rows that have no value yet.
func (v connectionsView) missing() int {
	n := 0
	for _, k := range slices.Concat(v.App, v.Keys, v.Agent) {
		if !k.set() && !k.Optional {
			n++
		}
	}
	return n
}

// lead is the line after the section's name in the top bar, before the count of missing values.
func (v connectionsView) lead() string {
	if n := v.keyCount(); n != 1 {
		return "GitHub and " + strconv.Itoa(n) + " keys"
	}
	return "GitHub and 1 key"
}

// keyCount is the keys the page lists, not counting one of a service nobody turned on that has no value.
func (v connectionsView) keyCount() int {
	n := 0
	for _, k := range slices.Concat(v.Keys, v.Agent) {
		if k.set() || !k.Optional {
			n++
		}
	}
	return n
}

// storedOn is the day a value was stored, as the row shows it beside who stored it.
func (v connectionsView) storedOn(c domain.SecretChip) string {
	at := c.SetAt.UTC()
	if at.Year() == v.now.UTC().Year() {
		return at.Format("2 Jan")
	}
	return at.Format("2 Jan 2006")
}

func missingNote(n int) string { return strconv.Itoa(n) + " missing" }

// hostsUse says what a key is used for: the hosts of the first rule that uses it.
func hostsUse(c domain.SecretChip) (string, bool) {
	if len(c.Hosts) == 0 {
		return "No rule uses it yet", true
	}
	hosts := make([]string, len(c.Hosts))
	for i, h := range c.Hosts {
		hosts[i] = h.String()
	}
	return strings.Join(hosts, ", "), false
}

// keyRowsOf splits the chips into the GitHub App's rows and every other key, one row each, by name.
func keyRowsOf(chips []domain.SecretChip, app domain.Credential, hasApp bool) (gh, keys []keyRow) {
	ghID := "github"
	if hasApp {
		ghID = app.Name
	}
	gh = appRows(chips, ghID, app, hasApp)
	for _, c := range chips {
		conn, field, _ := strings.Cut(c.Name, "/")
		switch {
		case conn == ghID && appFieldNames[field] != "":
		case conn == ghID:
			gh = append(gh, keyRowOf(c))
		default:
			keys = append(keys, keyRowOf(c))
		}
	}
	slices.SortFunc(keys, func(a, b keyRow) int { return strings.Compare(a.Name, b.Name) })
	return gh, keys
}

// appRows are the GitHub App's id, then its private key and webhook secret, each there stored or not.
func appRows(chips []domain.SecretChip, ghID string, app domain.Credential, hasApp bool) []keyRow {
	id := keyRow{Key: "credentials." + ghID + ".github_app.app_id", Name: "App id", Plain: true, Use: "Names the GitHub App that tasks act as", Doc: true}
	if hasApp {
		id.Value = strconv.FormatInt(app.App.AppID, 10)
	}
	out := []keyRow{id}
	for _, field := range []string{domain.FieldPrivateKey, domain.FieldWebhookSecret} {
		key := domain.SecretKey(ghID, field)
		c := domain.SecretChip{Name: key}
		if i := slices.IndexFunc(chips, func(c domain.SecretChip) bool { return c.Name == key }); i >= 0 {
			c = chips[i]
		}
		out = append(out, keyRow{Key: key, Name: appFieldNames[field], Plain: true, Use: appFieldUse[field], Why: appFieldWhy[field], Chip: c})
	}
	return out
}

// keyRowOf is a stored or named key: a key's value goes by the name before its slash, any other field by its whole name.
func keyRowOf(c domain.SecretChip) keyRow {
	conn, field, _ := strings.Cut(c.Name, "/")
	use, unused := hostsUse(c)
	row := keyRow{Key: c.Name, Name: c.Name, Use: use, Unused: unused, Chip: c}
	if field == domain.FieldValue {
		row.Name = conn
	}
	if conn == domain.SlackAppSecret {
		row.Use, row.Unused, row.Optional = slackAppUse, false, true
	}
	return row
}

// slackSurface is the name the portal keeps Slack's link state under, as the Slack adapter's source is named.
const slackSurface = "slack"

// slackAppUse says what the slack-app key is, as a person reads it.
const slackAppUse = "Lets moor hear mentions in Slack"

// slackLink is what the portal kept of its link to Slack. Known is false when the page cannot tell. Kept is false until a
// replica first wrote a state, and an empty Reason that was kept says a replica holds an open socket.
type slackLink struct {
	Reason      string
	Kept, Known bool
}

const (
	slackConnected  = "Slack is connected."
	slackConnecting = "Slack is connecting."
)

// words is what the slack-app row says of the link while its secret is set, and whether it is a warning. A link no
// replica opened yet, or whose last word is that the secret held no token, is connecting: the secret is set now, and a
// replica reads it again within seconds.
func (l slackLink) words() (note string, calm bool) {
	switch {
	case !l.Known:
		return "", false
	case l.Kept && l.Reason == "":
		return slackConnected, true
	case l.Reason == "" || l.Reason == domain.SlackNotConnected+domain.SlackNoToken:
		return slackConnecting, true
	}
	return l.Reason, false
}

// withSlackLink says under the slack-app row how its link is, only while its secret is set: connecting, connected, or
// why Slack is not connected. The portal keeps a reason on every install with no secret, and an organisation that never
// asked for Slack reads no sentence. It always lists the row, unset when the secret was never set, as the one place a
// person learns Slack can be turned on.
func withSlackLink(keys []keyRow, link slackLink) []keyRow {
	key := domain.SecretKey(domain.SlackAppSecret, domain.FieldValue)
	at := func() int { return slices.IndexFunc(keys, func(k keyRow) bool { return k.Key == key }) }
	if at() < 0 {
		keys = append(keys, keyRowOf(domain.SecretChip{Name: key}))
		slices.SortFunc(keys, func(a, b keyRow) int { return strings.Compare(a.Name, b.Name) })
	}
	if row := &keys[at()]; row.set() {
		row.Note, row.Calm = link.words()
	}
	return keys
}

// reachOf says how many repositories the GitHub App reaches and in whose organisation, and where its owner changes that.
func (s *server) reachOf(ctx context.Context) (string, string) {
	return reachLine(s.repoMenuOf(ctx).installed, s.appSlug(ctx))
}

// reachLine is the App's reach as words, and the link to the App's installation settings, empty while the slug is unknown.
func reachLine(repos []domain.Repo, slug string) (string, string) {
	if len(repos) == 0 {
		return "", ""
	}
	owners := map[string]bool{}
	var owner string
	for _, r := range repos {
		owner, _, _ = strings.Cut(string(r.Path), "/")
		owners[owner] = true
	}
	n := strconv.Itoa(len(repos)) + " repositories"
	if len(repos) == 1 {
		n = "1 repository"
	}
	in := owner
	if len(owners) > 1 {
		in = strconv.Itoa(len(owners)) + " GitHub organisations"
	}
	return "Reaches " + n + " in " + in + ".", installURL(slug)
}

// keysViewOf is the section's rows, without what the GitHub App reaches, which the section list's count needs none of.
func (s *server) keysViewOf(r *http.Request) (connectionsView, error) {
	base, err := s.orgSecretsView(r)
	if err != nil {
		return connectionsView{}, err
	}
	doc, err := s.deps.Settings.Newest(r.Context())
	if err != nil {
		return connectionsView{}, err //nolint:wrapcheck // the service names what it read
	}
	app, hasApp := doc.GitHubApp()
	gh, keys := keyRowsOf(base.Chips, app, hasApp)
	keys = withSlackLink(keys, s.slackLink(r.Context()))
	keys, agent := agentRows(keys, doc)
	return connectionsView{secretsView: base, App: gh, Keys: keys, Agent: agent, Page: "/settings/connections", now: s.now()}, nil
}

// agentRows parts keys into the other keys and the agent keys, those a model rule of the settings names.
func agentRows(keys []keyRow, doc domain.Settings) (other, agent []keyRow) {
	for _, k := range keys {
		conn, _, _ := strings.Cut(k.Key, "/")
		if ak, ok := doc.AgentKey(conn); ok {
			k.Use = usedFor(ak)
			agent = append(agent, k)
		} else {
			other = append(other, k)
		}
	}
	return other, agent
}

// slackLink is the state of the portal's link to Slack as it kept it. A read that fails says nothing, as the page does
// without the sentence.
func (s *server) slackLink(ctx context.Context) slackLink {
	if s.deps.Links == nil {
		return slackLink{}
	}
	reason, kept, err := s.deps.Links.SurfaceLink(ctx, slackSurface)
	if err != nil {
		return slackLink{}
	}
	return slackLink{Reason: reason, Kept: kept, Known: true}
}

func (s *server) connectionsViewOf(r *http.Request) (connectionsView, error) {
	v, err := s.keysViewOf(r)
	if err != nil {
		return connectionsView{}, err
	}
	v.Reach, v.ReachURL = s.reachOf(r.Context())
	return v, nil
}

// connectionsNote is the Connections entry's count in the section list: how many values are missing, if any.
func connectionsNote(missing int) sectionNote {
	if missing == 0 {
		return sectionNote{}
	}
	return sectionNote{Text: missingNote(missing), Warn: true}
}

func (s *server) connectionsPage(w http.ResponseWriter, r *http.Request) {
	v, err := s.connectionsViewOf(r)
	if err != nil {
		serverError(w, r, err)
		return
	}
	_, v.Adding = r.URL.Query()["add"]
	v.Adding = v.Adding && v.canEdit()
	render(w, r, http.StatusOK, connectionsPage(s.settingsPageData(r), v))
}
