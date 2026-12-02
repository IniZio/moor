package transcript

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/IniZio/moor/internal/domain"
)

// claudeLine is the part of a Claude Code transcript line read here. One reply of the model spans a line per
// content block, each with the reply's id and usage.
type claudeLine struct {
	Type    string `json:"type"`
	Message struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage struct {
			Input      int64 `json:"input_tokens"`
			CacheWrite int64 `json:"cache_creation_input_tokens"`
			Output     int64 `json:"output_tokens"`
		} `json:"usage"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

// claudeTally counts each model reply's tokens once by its id, the replies per model, and the tool calls by id.
type claudeTally struct {
	tokens map[string]int64
	models map[string]int
	calls  map[string]bool
}

// claudeUsage counts the tool calls and the tokens of each model reply once, across the session's files and its
// subagents'. The model is the one that gave most replies. A line that does not parse, such as one half written,
// is passed over.
func claudeUsage(r io.Reader) (domain.Usage, error) {
	t := claudeTally{tokens: map[string]int64{}, models: map[string]int{}, calls: map[string]bool{}}
	br := bufio.NewReader(r)
	for {
		b, err := br.ReadBytes('\n')
		t.add(b)
		if errors.Is(err, io.EOF) {
			return t.usage(), nil
		}
		if err != nil {
			return domain.Usage{}, fmt.Errorf("read the claude transcript: %w", err)
		}
	}
}

func (t claudeTally) add(b []byte) {
	var l claudeLine
	if json.Unmarshal(b, &l) != nil || l.Type != "assistant" || l.Message.ID == "" || l.Message.Model == "<synthetic>" {
		return
	}
	if _, seen := t.tokens[l.Message.ID]; !seen {
		t.models[l.Message.Model]++
	}
	u := l.Message.Usage
	t.tokens[l.Message.ID] = u.Input + u.CacheWrite + u.Output
	var blocks []struct{ Type, ID string }
	_ = json.Unmarshal(l.Message.Content, &blocks)
	for _, c := range blocks {
		if c.Type == "tool_use" {
			t.calls[c.ID] = true
		}
	}
}

func (t claudeTally) usage() domain.Usage {
	u := domain.Usage{Steps: len(t.calls)}
	for _, n := range t.tokens {
		u.Tokens += n
	}
	for m, n := range t.models {
		if n > t.models[u.Model] || (n == t.models[u.Model] && m < u.Model) {
			u.Model = m
		}
	}
	return u
}
