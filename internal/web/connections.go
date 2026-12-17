package web

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// connectionLabels name the services the settings already know. Any other connection shows its own name.
var connectionLabels = map[string]string{"github": "GitHub", "anthropic": "Anthropic", "openai": "OpenAI", "xai": "xAI"}

var fieldLabels = map[string]string{domain.FieldPrivateKey: "Private key", domain.FieldWebhookSecret: "Webhook secret", domain.FieldValue: "Key"}

// connField is one row of an opened connection: a key stored apart, or the GitHub App's id, which the settings document
// holds and this page only shows.
type connField struct {
	Label, Key string
	Chip       domain.SecretChip
	// Doc marks the App id, whose Value is its text, empty when the document names no App.
	Doc   bool
	Value string
}

func (f connField) set() bool {
	if f.Doc {
		return f.Value != ""
	}
	return f.Chip.Set()
}

// connection is a service tasks sign in to, with the stored keys that share the part of their names before the slash.
type connection struct {
	ID, Label string
	Fields    []connField
	AppID     int64
	hosts     []domain.HostPort
}

func (c connection) Ready() bool {
	for _, f := range c.Fields {
		if !f.set() {
			return false
		}
	}
	return true
}

// Use says what the connection is for, from the settings document: the GitHub App, or the hosts of the rule using its key.
func (c connection) Use() string {
	switch {
	case c.AppID > 0:
		return "Tasks act as GitHub App " + strconv.FormatInt(c.AppID, 10) + " to clone, push and open pull requests."
	case c.ID == "github":
		return "Tasks act as a GitHub App you own. Connect it first: tasks need it to clone a repository."
	case len(c.hosts) == 0:
		return "No rule in Settings uses it yet."
	}
	if more := len(c.hosts) - 1; more > 0 {
		return "Used for " + c.hosts[0].String() + ", and " + strconv.Itoa(more) + " more"
	}
	return "Used for " + c.hosts[0].String()
}

// connectionsView is the Connections tab. Open is the connection drawn opened, and Empty is true while no key is stored,
// when GitHub is the one thing offered.
type connectionsView struct {
	secretsView
	Conns []connection
	Open  string
	Empty bool
}

func (v connectionsView) canEdit() bool { return !v.ReadOnly }

func (v connectionsView) canAdd() bool { return v.canEdit() && !v.Empty }

func (v connectionsView) offersGitHub(c connection) bool { return v.Empty && c.ID == "github" }

func labelOf(id string) string {
	if l, ok := connectionLabels[id]; ok {
		return l
	}
	return id
}

// connectionsOf groups the chips into connections, GitHub first and always there, since tasks clone through it.
func connectionsOf(chips []domain.SecretChip, app domain.Credential, hasApp bool) []connection {
	ghID := "github"
	if hasApp {
		ghID = app.Name
	}
	gh := connection{ID: ghID, Label: "GitHub"}
	if hasApp {
		gh.AppID = app.App.AppID
	}
	by := map[string]*connection{ghID: &gh}
	order := []string{ghID}
	for _, c := range chips {
		id, field, _ := strings.Cut(c.Name, "/")
		conn, ok := by[id]
		if !ok {
			conn = &connection{ID: id, Label: labelOf(id)}
			by[id], order = conn, append(order, id)
		}
		label, known := fieldLabels[field]
		if !known {
			label = field
		}
		conn.Fields = append(conn.Fields, connField{Label: label, Key: c.Name, Chip: c})
		if conn.hosts == nil {
			conn.hosts = c.Hosts
		}
	}
	gh.Fields = githubFields(gh, app, hasApp)
	out := make([]connection, len(order))
	for i, id := range order {
		out[i] = *by[id]
	}
	return out
}

// githubFields puts the App id first, then the private key and the webhook secret, each there stored or not, then any
// other key stored under the App's name.
func githubFields(gh connection, app domain.Credential, hasApp bool) []connField {
	id := connField{Label: "App id", Key: "credentials." + gh.ID + ".github_app.app_id", Doc: true}
	if hasApp {
		id.Value = strconv.FormatInt(app.App.AppID, 10)
	}
	out := []connField{id}
	rest := gh.Fields
	for _, field := range []string{domain.FieldPrivateKey, domain.FieldWebhookSecret} {
		key := domain.SecretKey(gh.ID, field)
		f := connField{Label: fieldLabels[field], Key: key, Chip: domain.SecretChip{Name: key}}
		for i, r := range rest {
			if r.Key == key {
				f, rest = r, append(rest[:i:i], rest[i+1:]...)
				break
			}
		}
		out = append(out, f)
	}
	return append(out, rest...)
}

func anySet(chips []domain.SecretChip) bool {
	for _, c := range chips {
		if c.Set() {
			return true
		}
	}
	return false
}

func (s *server) connectionsViewOf(r *http.Request, open string) (connectionsView, error) {
	base, err := s.orgSecretsView(r)
	if err != nil {
		return connectionsView{}, err
	}
	doc, err := s.deps.Settings.Newest(r.Context())
	if err != nil {
		return connectionsView{}, err //nolint:wrapcheck // the service names what it read
	}
	app, hasApp := doc.GitHubApp()
	return connectionsView{secretsView: base, Conns: connectionsOf(base.Chips, app, hasApp), Open: open, Empty: !anySet(base.Chips)}, nil
}

func (s *server) connectionsPage(w http.ResponseWriter, r *http.Request) {
	v, err := s.connectionsViewOf(r, r.URL.Query().Get("open"))
	if err != nil {
		serverError(w, r, err)
		return
	}
	render(w, r, http.StatusOK, connectionsPage(s.settingsPageData(r), v))
}
