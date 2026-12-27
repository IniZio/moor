package yamlfile

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
)

// SettingsDoc is a parsed settings document. It keeps the YAML tree of the text it came from, with no secret field in
// it, so that Render keeps the comments, key order and quoting of the text.
type SettingsDoc struct {
	settings domain.Settings
	src      *yaml.Node
	dropped  string
	secrets  []domain.NewSecret
}

func (d SettingsDoc) Settings() domain.Settings { return d.settings }

// Secrets are the secret values a document ReadSettings read held, lifted out of it. A stored document holds none.
func (d SettingsDoc) Secrets() []domain.NewSecret { return d.secrets }

// Dropped is the line that says a key the text held is no longer used and is left out of Render, or empty.
func (d SettingsDoc) Dropped() string { return d.dropped }

// droppedRepositories is what a save says of a document that still holds the repositories key.
const droppedRepositories = "repositories is no longer used, so it was left out: tasks run on the repositories the GitHub App is installed on."

// SecretRefusal is what a document being saved is refused with on each line that holds a secret field. It never
// holds what the field says.
const SecretRefusal = "Key values are set in Connections or on the Keys tab of a repository, not in this document."

// ParseSettings reads a settings document that is being saved, refusing every secret field it holds.
func ParseSettings(data []byte) (SettingsDoc, error) {
	doc, fields, err := parseSettings(data)
	if err != nil {
		return SettingsDoc{}, err
	}
	if len(fields) > 0 {
		return SettingsDoc{}, refuseSecrets(fields)
	}
	return doc, nil
}

// ReadSettings reads a stored or seed document, which may hold secret fields: a stored one as set or not set, a seed
// one as the secret itself. The document comes back without them, and with the secrets themselves lifted out.
func ReadSettings(data []byte) (SettingsDoc, error) {
	doc, fields, err := parseSettings(data)
	if err != nil || doc.src == nil {
		return doc, err
	}
	stray := map[*yaml.Node]string{}
	for _, f := range fields {
		if c, _ := dropKey(f.parent, f.key); c != "" {
			stray[f.parent] = joinComments(stray[f.parent], c)
		}
		if f.secret != nil {
			doc.secrets = append(doc.secrets, *f.secret)
		}
	}
	dropEmptyCredentials(doc.src.Content[0], stray)
	return doc, nil
}

// dropEmptyCredentials drops each credential left with no key once its secret fields are gone, and credentials itself
// when none is left. stray holds the comments of the fields that left a credential empty, by that credential's
// mapping, and every comment moves to a key that stays.
func dropEmptyCredentials(root *yaml.Node, stray map[*yaml.Node]string) {
	creds := value(root, "credentials")
	if creds == nil || creds.Kind != yaml.MappingNode {
		return
	}
	left := ""
	for i := len(creds.Content) - 2; i >= 0; i -= 2 {
		left = joinComments(dropIfEmpty(creds, i, stray), left)
	}
	if i := keyIndex(root, "credentials"); len(creds.Content) == 0 && i >= 0 {
		root.Content[i].HeadComment = joinComments(root.Content[i].HeadComment, left)
		dropKey(root, "credentials")
	}
}

func refuseSecrets(fields []secretField) error {
	errs := make(ParseErrors, len(fields))
	for i, f := range fields {
		errs[i] = ParseError{Line: f.line, Msg: SecretRefusal}
	}
	return errs
}

func parseSettings(data []byte) (SettingsDoc, []secretField, error) {
	doc, err := load(data)
	if err != nil {
		return SettingsDoc{}, nil, err
	}
	if doc == nil || isNull(doc.Content[0]) {
		return SettingsDoc{}, nil, nil
	}
	dropped := ""
	if _, ok := dropKey(doc.Content[0], "repositories"); ok {
		dropped = droppedRepositories
	}
	w := &walker{}
	s := w.settings(doc.Content[0])
	if len(w.errs) > 0 {
		return SettingsDoc{}, nil, w.errs
	}
	if err := s.Validate(); err != nil {
		return SettingsDoc{}, nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return SettingsDoc{settings: s, src: doc, dropped: dropped}, w.secrets, nil
}

// dropIfEmpty drops the credential at i of creds when nothing is left in it, and gives back its comments that found no
// key.
func dropIfEmpty(creds *yaml.Node, i int, stray map[*yaml.Node]string) string {
	k, c := creds.Content[i], creds.Content[i+1]
	if c.Kind != yaml.MappingNode || len(c.Content) > 0 {
		return ""
	}
	k.HeadComment = joinComments(k.HeadComment, stray[c])
	lost, _ := dropKey(creds, k.Value)
	return lost
}

// dropKey takes key and its value out of the mapping m. Its head comment goes to the key after it, or else to the
// foot of the key before it, and its foot comment to the key before it, or else to the head of the key after it. What
// finds no key, when m is left empty, comes back as unplaced.
func dropKey(m *yaml.Node, key string) (unplaced string, dropped bool) {
	i := keyIndex(m, key)
	if i < 0 {
		return "", false
	}
	var prev, next *yaml.Node
	if i >= 2 {
		prev = m.Content[i-2]
	}
	if i+2 < len(m.Content) {
		next = m.Content[i+2]
	}
	k := m.Content[i]
	m.Content = append(m.Content[:i], m.Content[i+2:]...)
	if !toNext(k.HeadComment, next) && !toPrev(k.HeadComment, prev) {
		unplaced = k.HeadComment
	}
	if !toPrev(k.FootComment, prev) && !toNext(k.FootComment, next) {
		unplaced = joinComments(unplaced, k.FootComment)
	}
	return unplaced, true
}

// keyIndex is the index in m.Content of key, or -1 when the mapping m has none.
func keyIndex(m *yaml.Node, key string) int {
	if m.Kind != yaml.MappingNode {
		return -1
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return i
		}
	}
	return -1
}

func toNext(c string, next *yaml.Node) bool {
	if next == nil {
		return false
	}
	next.HeadComment = joinComments(c, next.HeadComment)
	return true
}

func toPrev(c string, prev *yaml.Node) bool {
	if prev == nil {
		return false
	}
	prev.FootComment = joinComments(prev.FootComment, c)
	return true
}

func joinComments(a, b string) string { return strings.TrimSpace(a + "\n" + b) }

// secretField is a secret field a document holds: key in the mapping parent, on line. secret is what it holds when
// that is a secret itself, not the set or not set a stored document says.
type secretField struct {
	parent *yaml.Node
	key    string
	line   int
	secret *domain.NewSecret
}

// storedStates are what a stored document says in a secret field.
var storedStates = []string{"set", "not set"}

var settingsKeys = []string{"harness", "session_days", "experiments", "held_out", "protected_branches", "preset_hosts", "credentials", "rules", "allow", "connections"}

// oldKeys are the keys of the settings before credentials and rules. A document holding one is refused by name.
var oldKeys = map[string]string{
	"allow":       "allow is now per rule: write a block under rules with hosts and allow",
	"connections": "connections are now credentials and rules: put the secret under credentials and its hosts and inject under rules",
}

func (w *walker) settings(root *yaml.Node) domain.Settings {
	var s domain.Settings
	o := w.object(root, "the file", settingsKeys)
	if o == nil {
		return s
	}
	for _, key := range o.order {
		if msg, old := oldKeys[key]; old {
			w.failAt(keyLine(o.node, key), "%s", msg)
		}
	}
	s.Harness = w.harness(o)
	s.SessionDays = w.sessionDays(o)
	if n, ok := o.get("experiments"); ok {
		s.Experiments = w.experiments(n)
	}
	if n, ok := o.get("held_out"); ok {
		s.HeldOut = w.heldOut(n)
	}
	if n, ok := o.get("protected_branches"); ok {
		s.ProtectedBranches = w.protectedBranches(n)
	}
	if n, ok := o.get("preset_hosts"); ok {
		s.PresetHosts = w.presetHosts(n)
	}
	if n, ok := o.get("credentials"); ok {
		s.Credentials = w.credentials(n)
	}
	if n, ok := o.get("rules"); ok {
		s.Rules = w.rules(n, s.Credentials)
	}
	return s
}

// sessionDays reads session_days, a whole number; its bounds are the settings' to check. Zero when it is out.
func (w *walker) sessionDays(o *object) int {
	n, ok := o.get("session_days")
	if !ok {
		return 0
	}
	days, err := strconv.Atoi(n.Value)
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!int" || err != nil {
		w.fail(n, "session_days must be a whole number of days, such as 30")
		return 0
	}
	return days
}

func (w *walker) experiments(n *yaml.Node) []domain.Experiment {
	var out []domain.Experiment
	w.named(n, "experiments", func(name string, val *yaml.Node) {
		o := w.object(val, "experiment "+name, []string{"field", "arms"})
		if o == nil {
			return
		}
		e := domain.Experiment{Name: name}
		if f := w.required(o, "field"); f != nil {
			e.Field, _ = w.text(f, "field")
		}
		if a := w.required(o, "arms"); a != nil {
			e.Arms = w.arms(a, name)
		}
		out = append(out, e)
	})
	return out
}

func (w *walker) heldOut(n *yaml.Node) domain.HeldOut {
	var h domain.HeldOut
	o := w.object(n, "held_out", []string{"recent", "cases"})
	if o == nil {
		return h
	}
	if r, ok := o.get("recent"); ok {
		v, err := strconv.Atoi(r.Value)
		if r.ShortTag() != "!!int" || err != nil {
			w.fail(r, "held_out recent must be a whole number")
		}
		h.Recent = &v
	}
	if c, ok := o.get("cases"); ok {
		h.Cases = w.heldOutCases(c)
	}
	return h
}

func (w *walker) heldOutCases(n *yaml.Node) []domain.HeldOutCase {
	var out []domain.HeldOutCase
	for _, item := range w.list(n, "held_out cases") {
		if o := w.object(item, "a held_out case", []string{"spec", "input"}); o != nil {
			spec, _ := w.text(w.required(o, "spec"), "spec")
			input, _ := w.text(w.required(o, "input"), "input")
			out = append(out, domain.HeldOutCase{Spec: spec, Input: input})
		}
	}
	return out
}

func (w *walker) arms(n *yaml.Node, name string) []domain.Arm {
	o := w.object(n, "arms of "+name, nil)
	if o == nil {
		return nil
	}
	var out []domain.Arm
	for _, value := range o.order {
		v := o.vals[value]
		weight, err := strconv.Atoi(v.Value)
		if v.ShortTag() != "!!int" || err != nil {
			w.fail(v, "arm %s of %s needs a weight, a whole number", value, name)
		}
		out = append(out, domain.Arm{Value: value, Weight: weight})
	}
	return out
}

// keyLine is the line of key in a mapping.
func keyLine(m *yaml.Node, key string) int {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i].Line
		}
	}
	return m.Line
}

// named walks a mapping of names to blocks, checking each name.
func (w *walker) named(n *yaml.Node, what string, each func(name string, val *yaml.Node)) {
	o := w.object(n, what, nil)
	if o == nil {
		return
	}
	for _, name := range o.order {
		if _, err := domain.ParseName(name); err != nil {
			w.failAt(keyLine(o.node, name), "%v", err)
			continue
		}
		each(name, o.vals[name])
	}
}

func (w *walker) credentials(n *yaml.Node) []domain.Credential {
	var out []domain.Credential
	w.named(n, "credentials", func(name string, val *yaml.Node) {
		if c, ok := w.credential(name, val); ok {
			out = append(out, c)
		}
	})
	return out
}

// credential reads a GitHub App. An entry of value alone is the secret field a stored document held for a credential
// that now needs no entry, so it makes none.
func (w *walker) credential(name string, n *yaml.Node) (domain.Credential, bool) {
	c := domain.Credential{Name: name}
	o := w.object(n, "credentials."+name, []string{"value", "github_app"})
	if o == nil {
		return c, false
	}
	before := len(w.errs)
	_, hasValue := o.get("value")
	app, hasApp := o.get("github_app")
	switch {
	case hasValue && hasApp:
		w.fail(o.node, "credential %s has value or github_app, one of them", name)
	case hasValue:
		w.secret(o, "value", domain.SecretKey(name, domain.FieldValue))
		return c, false
	case !hasApp:
		w.fail(o.node, "credential %s needs github_app: a rule names any other credential by its name alone, with no entry here", name)
	default:
		c.App = w.githubApp(name, app)
	}
	return c, len(w.errs) == before
}

func (w *walker) githubApp(name string, n *yaml.Node) *domain.GitHubApp {
	o := w.object(n, "github_app", []string{"app_id", "private_key", "webhook_secret", "api_url"})
	if o == nil {
		return nil
	}
	app := &domain.GitHubApp{}
	if id := w.required(o, "app_id"); id != nil {
		n, err := strconv.ParseInt(id.Value, 10, 64)
		if id.ShortTag() != "!!int" || err != nil || n <= 0 {
			w.fail(id, "app_id must be the number of the GitHub App")
		}
		app.AppID = n
	}
	for _, field := range []string{domain.FieldPrivateKey, domain.FieldWebhookSecret} {
		w.secret(o, field, domain.SecretKey(name, field))
	}
	if u, ok := o.get("api_url"); ok {
		app.APIURL, _ = w.text(u, "api_url")
	}
	return app
}

// secret notes the secret field key of o, when o holds it, never putting what it says into a message.
func (w *walker) secret(o *object, key, secretKey string) {
	n, ok := o.get(key)
	if !ok {
		return
	}
	f := secretField{parent: o.node, key: key, line: keyLine(o.node, key)}
	if n.Kind == yaml.ScalarNode && !isNull(n) && n.Value != "" && !slices.Contains(storedStates, n.Value) {
		f.secret = &domain.NewSecret{Key: secretKey, Value: n.Value}
	}
	w.secrets = append(w.secrets, f)
}

// Render prints the document. A document that came from ParseSettings or ReadSettings keeps its comments, key order
// and scalar styles, and any other prints in the order of the type.
func (d SettingsDoc) Render() ([]byte, error) {
	src := d.src
	if src == nil {
		src = fresh(d.settings)
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	err := enc.Encode(src)
	if err == nil {
		err = enc.Close()
	}
	if err != nil {
		return nil, fmt.Errorf("render settings: %w", err)
	}
	return buf.Bytes(), nil
}
