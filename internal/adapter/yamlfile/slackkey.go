package yamlfile

import (
	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
)

var slackKeys = []string{"channel", "default"}

// slackKey reads the slack key of a repository spec: the channel as text, or a mapping of channel and default.
func (w *walker) slackKey(n *yaml.Node) domain.SlackKey {
	const key = string(domain.NotifySlack)
	if n.Kind != yaml.MappingNode {
		text, _ := w.text(n, key)
		return domain.SlackKey{Channel: text}
	}
	var k domain.SlackKey
	o := w.object(n, key, slackKeys)
	if c := w.required(o, "channel"); c != nil {
		k.Channel, _ = w.text(c, key+" channel")
	}
	if d, ok := o.get("default"); ok {
		k.Default = w.flag(d, key+" default")
	}
	return k
}
