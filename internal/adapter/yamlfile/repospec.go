package yamlfile

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
)

var (
	repoSpecKeys = func() (names []string) {
		for _, k := range domain.RepoSpecKeys() {
			names = append(names, k.Name)
		}
		return names
	}()
	repoSecretKeys = []string{"hosts", "secret", "send", "allow", "ask", "env"}
)

// secretEnvText is the env value that stands for the secret, as placeholder does in an org rule.
const secretEnvText = "secret"

// ParseRepoSpec reads a repository spec that is being saved, refusing the secret key of a secrets block. A document
// with no keys, or none at all, is valid and changes nothing. It returns ParseErrors listing every problem found.
func ParseRepoSpec(data []byte) (domain.RepoSpec, error) {
	s, _, fields, err := parseRepoSpec(data)
	if err != nil {
		return domain.RepoSpec{}, err
	}
	if len(fields) > 0 {
		return domain.RepoSpec{}, refuseSecrets(fields)
	}
	return s, nil
}

// ReadRepoSpec reads a stored spec, whose secrets blocks may say secret: stored, and gives its text without that key.
func ReadRepoSpec(data []byte) (domain.RepoSpec, []byte, error) {
	s, doc, fields, err := parseRepoSpec(data)
	if err != nil || len(fields) == 0 {
		return s, data, err
	}
	for _, f := range fields {
		dropKey(f.parent, f.key)
	}
	out, err := encode(doc)
	return s, out, err
}

func parseRepoSpec(data []byte) (domain.RepoSpec, *yaml.Node, []secretField, error) {
	doc, err := load(data)
	if err != nil {
		return domain.RepoSpec{}, nil, nil, err
	}
	if doc == nil || isNull(doc.Content[0]) {
		return domain.RepoSpec{}, nil, nil, nil
	}
	w := &walker{}
	s := w.repoSpec(doc.Content[0])
	if len(w.errs) > 0 {
		return domain.RepoSpec{}, nil, nil, w.errs
	}
	if err := s.Validate(); err != nil {
		return domain.RepoSpec{}, nil, nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return s, doc, w.secrets, nil
}

func (w *walker) repoSpec(root *yaml.Node) domain.RepoSpec {
	var s domain.RepoSpec
	o := w.object(root, "the file", repoSpecKeys)
	if o == nil {
		return s
	}
	if n, ok := o.get("hosts"); ok {
		s.Hosts = w.repoHosts(n, nil)
	}
	if n, ok := o.get("etc_hosts"); ok {
		s.EtcHosts = w.etcHosts(n)
	}
	if n, ok := o.get("setup"); ok {
		s.Setup = w.setupLine(n)
	}
	if n, ok := o.get("secrets"); ok {
		w.named(n, "secrets", func(name string, val *yaml.Node) {
			if r, ok := w.repoSecret(name, val); ok {
				s.Secrets = append(s.Secrets, r)
			}
		})
	}
	if n, ok := o.get("read"); ok {
		s.Read = w.readList(n)
	}
	s.Prompts = w.prompts(o)
	if n, ok := o.get(string(domain.NotifySlack)); ok {
		s.Channel, _ = w.text(n, string(domain.NotifySlack))
	}
	return s
}

// repoHosts reads a list whose items are a host, or a one-key mapping of a host to the entries it allows. refuse, when
// given, says why a host may not be listed, alone when it has no entries.
func (w *walker) repoHosts(n *yaml.Node, refuse func(h domain.HostPort, alone bool) string) []domain.HostAllow {
	var out []domain.HostAllow
	for _, item := range w.list(n, "hosts") {
		host, allow, ok := w.repoHost(item)
		if !ok {
			continue
		}
		if refuse != nil {
			if why := refuse(host, item.Kind == yaml.ScalarNode); why != "" {
				w.fail(item, "%s", why)
				continue
			}
		}
		if slices.ContainsFunc(out, func(h domain.HostAllow) bool { return h.Host == host }) {
			w.fail(item, "host %s is listed twice", host)
			continue
		}
		out = append(out, domain.HostAllow{Host: host, Allow: allow})
	}
	return out
}

func (w *walker) repoHost(item *yaml.Node) (domain.HostPort, []domain.Entry, bool) {
	var hostNode, entries *yaml.Node
	switch {
	case item.Kind == yaml.ScalarNode:
		hostNode = item
	case item.Kind == yaml.MappingNode && len(item.Content) == 2:
		hostNode, entries = item.Content[0], item.Content[1]
	default:
		w.fail(item, "a host is text, or one host with the entries it allows")
		return domain.HostPort{}, nil, false
	}
	text, ok := w.text(hostNode, "a host")
	if !ok {
		return domain.HostPort{}, nil, false
	}
	host, err := domain.ParseHostPort(text)
	if err != nil {
		w.fail(hostNode, "%v", err)
		return domain.HostPort{}, nil, false
	}
	if entries == nil {
		return host, domain.DefaultHostAllow(), true
	}
	list := w.entries(entries, "the entries of "+text)
	if len(list) == 0 {
		w.fail(entries, "%s needs at least one entry", text)
		return domain.HostPort{}, nil, false
	}
	return host, list, true
}

func (w *walker) etcHosts(n *yaml.Node) []domain.EtcHost {
	o := w.object(n, "etc_hosts", nil)
	if o == nil {
		return nil
	}
	var out []domain.EtcHost
	for _, name := range o.order {
		host, err := domain.ParseHostPattern(name)
		if err != nil || strings.HasPrefix(name, "*") {
			w.failAt(keyLine(o.node, name), "etc_hosts name %q is not a host name", name)
			continue
		}
		addr, ok := w.text(o.vals[name], "an etc_hosts address")
		if !ok {
			continue
		}
		if _, err := netip.ParseAddr(addr); err != nil && addr != domain.BoxAddr {
			w.fail(o.vals[name], "etc_hosts %s needs an IP address or %s", name, domain.BoxAddr)
			continue
		}
		out = append(out, domain.EtcHost{Name: host, Addr: addr})
	}
	return out
}

func (w *walker) setupLine(n *yaml.Node) string {
	text, ok := w.text(n, "setup")
	if ok && strings.ContainsAny(text, "\r\n") {
		w.fail(n, "setup is one line")
		return ""
	}
	return text
}

func (w *walker) readList(n *yaml.Node) []domain.Repo {
	var out []domain.Repo
	for _, item := range w.list(n, "read") {
		text, ok := w.text(item, "a repository")
		if !ok {
			continue
		}
		repo, err := domain.ParseRepo(text)
		switch {
		case err != nil || len(strings.Split(text, "/")) != 3:
			w.fail(item, "read %q is not host/owner/name", text)
		case slices.Contains(out, repo):
			w.fail(item, "repository %s is listed twice", text)
		default:
			out = append(out, repo)
		}
	}
	return out
}

// repoSecret reads a credentialed host of this repository alone, as a rule whose credential is the block's name. Its
// value is stored apart from the text. secret: stored is the key a stored spec may still hold.
func (w *walker) repoSecret(name string, n *yaml.Node) (domain.Rule, bool) {
	r := domain.Rule{Name: name, Credential: name}
	o := w.object(n, "secrets."+name, repoSecretKeys)
	if o == nil {
		return r, false
	}
	before := len(w.errs)
	r.Hosts = w.ruleHosts(w.required(o, "hosts"))
	w.secret(o, "secret", name)
	r.Inject = w.inject(w.required(o, "send"))
	r.Allow = w.access(w.required(o, "allow"))
	if v, ok := o.get("ask"); ok {
		r.Ask = w.entries(v, "ask")
	}
	if v, ok := o.get("env"); ok {
		r.BoxEnv = w.boxEnv(secretAsPlaceholder(v), name)
	}
	return r, len(w.errs) == before
}

// secretAsPlaceholder is the env mapping with each value of secret read as the org rule's placeholder.
func secretAsPlaceholder(n *yaml.Node) *yaml.Node {
	if n.Kind != yaml.MappingNode {
		return n
	}
	out := *n
	out.Content = make([]*yaml.Node, len(n.Content))
	for i, c := range n.Content {
		cp := *c
		if i%2 == 1 && c.Kind == yaml.ScalarNode && c.Value == secretEnvText {
			cp.Value = domain.PlaceholderText
		}
		out.Content[i] = &cp
	}
	return &out
}
