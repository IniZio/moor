package shadowforge

import (
	"cmp"
	"encoding/json"
	"regexp"
)

// sel is one item of a GraphQL selection set: a field, an inline fragment (name "..."), or a named fragment's spread.
type sel struct {
	alias, name, on, spread string
	args                    map[string]any
	sub                     []sel
}

// resolver is a field that takes arguments, or does a write: it answers the field's value.
type resolver func(args map[string]any) (any, error)

// gql is one parsed request: its operation, root selections and named fragments.
type gql struct {
	op    string
	root  []sel
	frags map[string][]sel
	toks  []string
	i     int
	vars  map[string]any
}

// parseGQL reads the small GraphQL that gh and the GitHub clients send: one operation, fragments, aliases and
// arguments. Directives and default values are not read.
func parseGQL(query string, vars map[string]any) *gql {
	g := &gql{op: "query", frags: map[string][]sel{}, vars: vars}
	for _, t := range token.FindAllString(query, -1) {
		if t[0] != '#' {
			g.toks = append(g.toks, t)
		}
	}
	for g.i < len(g.toks) {
		switch tok := g.next(); tok {
		case "{":
			g.root = g.set()
		case "query", "mutation", "subscription":
			g.op = tok
			g.header()
		case "fragment":
			name := g.next()
			g.i += 3 // on, its type, {
			g.frags[name] = g.set()
		}
	}
	return g
}

// token is one GraphQL token: a string, a comment, a spread, a name or number, or one punctuator. Commas are blank.
var token = regexp.MustCompile(`"(?:\\.|[^"\\])*"|#[^\n]*|\.\.\.|[\w-]+|[^\s,]`)

// header skips an operation's name and variable definitions, up to its selection set.
func (g *gql) header() {
	for g.peek() != "{" && g.peek() != "" {
		if g.next() == "(" {
			g.skipTo(")")
		}
	}
}

func (g *gql) peek() string {
	if g.i < len(g.toks) {
		return g.toks[g.i]
	}
	return ""
}

func (g *gql) next() string { t := g.peek(); g.i++; return t }

func (g *gql) skipTo(end string) {
	for t := g.next(); t != end && t != ""; t = g.next() {
	}
}

// set reads a selection set whose { is read.
func (g *gql) set() []sel {
	var out []sel
	for t := g.next(); t != "}" && t != ""; t = g.next() {
		out = append(out, g.item(t))
	}
	return out
}

// item reads the selection that starts with t.
func (g *gql) item(t string) sel {
	s := sel{name: t}
	switch {
	case t == "..." && g.peek() == "on":
		g.next()
		s.on = g.next()
	case t == "..." && g.peek() != "{":
		return sel{spread: g.next()}
	case g.peek() == ":":
		g.next()
		s.alias, s.name = t, g.next()
	}
	if g.peek() == "(" {
		g.next()
		s.args = g.object(")")
	}
	if g.peek() == "{" {
		g.next()
		s.sub = g.set()
	}
	return s
}

// object reads name: value pairs up to end, whose opening is read.
func (g *gql) object(end string) map[string]any {
	m := map[string]any{}
	for k := g.next(); k != end && k != ""; k = g.next() {
		g.next()
		m[k] = g.value()
	}
	return m
}

func (g *gql) value() any {
	switch t := g.next(); t {
	case "$":
		return g.vars[g.next()]
	case "{":
		return g.object("}")
	case "[":
		var l []any
		for g.peek() != "]" && g.peek() != "" {
			l = append(l, g.value())
		}
		g.next()
		return l
	default:
		var v any
		if json.Unmarshal([]byte(t), &v) != nil {
			return t
		}
		return v
	}
}

// project answers sels from v, calling each resolver it meets with the field's arguments.
func (g *gql) project(v any, sels []sel) (any, error) {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		return out, g.fill(out, x, sels)
	case []map[string]any:
		out := make([]any, len(x))
		for i, e := range x {
			var err error
			if out[i], err = g.project(e, sels); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	return v, nil
}

func (g *gql) fill(out, obj map[string]any, sels []sel) error {
	for _, s := range sels {
		if err := g.one(out, obj, s); err != nil {
			return err
		}
	}
	return nil
}

func (g *gql) one(out, obj map[string]any, s sel) error {
	switch typ := obj["__typename"]; {
	case s.spread != "":
		return g.fill(out, obj, g.frags[s.spread])
	case s.name == "..." && (s.on == "" || typ == nil || typ == s.on):
		return g.fill(out, obj, s.sub)
	case s.name == "...":
		return nil
	}
	v := obj[s.name]
	if r, ok := v.(resolver); ok {
		var err error
		if v, err = r(s.args); err != nil {
			return err
		}
	}
	p, err := g.project(v, s.sub)
	out[cmp.Or(s.alias, s.name)] = p
	return err
}
