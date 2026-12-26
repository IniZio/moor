package yamlfile

import (
	"strconv"

	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
)

// declNodes keeps the nodes of the outputs and check keys, so a refusal of the domain lands on the line of the key at
// fault.
type declNodes struct {
	outs map[string]*outputNodes
	// from is the key of check.from, nil when the file has no check.
	from *yaml.Node
}

type outputNodes struct {
	key  *yaml.Node
	obj  *object
	cols map[string]*columnNodes
}

type columnNodes struct {
	key *yaml.Node
	obj *object
}

// keyOf is the key node of name in o, the one whose line a refusal of that key names.
func keyOf(o *object, name string) *yaml.Node {
	for i := 0; i+1 < len(o.node.Content); i += 2 {
		if o.node.Content[i].Value == name {
			return o.node.Content[i]
		}
	}
	return o.node
}

// outputs reads the optional outputs and check keys. This walker reads their shape and the domain checks what they
// mean, as DeclareOutputs does: each of its refusals comes back at the line of the key it names. A file whose outputs
// or check have a shape problem is not handed to the domain, so each problem is told once.
func (w *walker) outputs(o *object) domain.Declared {
	on, hasOutputs := o.get("outputs")
	cn, hasCheck := o.get("check")
	if !hasOutputs && !hasCheck {
		return domain.Declared{}
	}
	before := len(w.errs)
	nodes := &declNodes{outs: map[string]*outputNodes{}}
	var outs []domain.OutputDecl
	if hasOutputs {
		outs = w.outputDecls(on, nodes)
	}
	check := ""
	if hasCheck {
		check = w.checkFrom(cn, nodes)
	}
	if len(w.errs) > before {
		return domain.Declared{}
	}
	d, errs := domain.DeclareOutputs(outs, check)
	for _, e := range errs {
		w.fail(nodes.locate(o, e), "%s", e.Msg)
	}
	return d
}

// locate finds the key a refusal names: the key inside the column or output when it has one, else the column's or
// the output's own key.
func (n *declNodes) locate(top *object, e domain.DeclError) *yaml.Node {
	if e.Key == "check" && e.Output == "" && n.from != nil {
		return n.from
	}
	on, ok := n.outs[e.Output]
	if !ok || on.obj == nil {
		return keyOf(top, "outputs")
	}
	if e.Column == "" {
		return keyWithin(on.obj, e.Key, on.key)
	}
	cn, ok := on.cols[e.Column]
	if !ok || cn.obj == nil {
		return on.key
	}
	return keyWithin(cn.obj, e.Key, cn.key)
}

// keyWithin is the key node of key in o when the refusal names one o holds, else fallback, the key of o itself.
func keyWithin(o *object, key string, fallback *yaml.Node) *yaml.Node {
	if key != "" && o.vals[key] != nil {
		return keyOf(o, key)
	}
	return fallback
}

// outputDecls reads the outputs map into declarations, in the file's order. A map that lists nothing is an empty list,
// not nil, which is how the domain tells it from a file with no outputs key.
func (w *walker) outputDecls(n *yaml.Node, nodes *declNodes) []domain.OutputDecl {
	r := w.object(n, "outputs", nil)
	if r == nil {
		return nil
	}
	outs := make([]domain.OutputDecl, 0, len(r.order))
	for _, name := range r.order {
		d := domain.OutputDecl{Name: name}
		on := &outputNodes{key: keyOf(r, name), cols: map[string]*columnNodes{}}
		nodes.outs[name] = on
		on.obj = w.object(r.vals[name], "output "+name, []string{"type", "columns"})
		if on.obj != nil {
			w.outputDecl(&d, on)
		}
		outs = append(outs, d)
	}
	return outs
}

// outputDecl reads the type and columns keys of one output, whose map is on.obj.
func (w *walker) outputDecl(d *domain.OutputDecl, on *outputNodes) {
	if t, ok := on.obj.get("type"); ok {
		if text, ok := w.text(t, "the type of output "+d.Name); ok {
			d.Type = domain.OutputType(text)
		}
	}
	if c, ok := on.obj.get("columns"); ok {
		d.Columns = w.columnDecls(d.Name, c, on)
	}
}

func (w *walker) columnDecls(output string, n *yaml.Node, on *outputNodes) []domain.ColumnDecl {
	r := w.object(n, "columns of "+output, nil)
	if r == nil {
		return nil
	}
	cols := make([]domain.ColumnDecl, 0, len(r.order))
	for _, name := range r.order {
		d := domain.ColumnDecl{Name: name}
		cn := &columnNodes{key: keyOf(r, name)}
		on.cols[name] = cn
		cn.obj = w.object(r.vals[name], "column "+name, []string{"type", "required", "unique", "required_when", "of"})
		if cn.obj != nil {
			w.columnDecl(&d, cn.obj)
		}
		cols = append(cols, d)
	}
	return cols
}

func (w *walker) columnDecl(d *domain.ColumnDecl, o *object) {
	if t, ok := o.get("type"); ok {
		if text, ok := w.text(t, "the type of column "+d.Name); ok {
			d.Type = domain.ColumnType(text)
		}
	}
	d.Required = w.flagIn(o, "required")
	d.Unique = w.flagIn(o, "unique")
	if n, ok := o.get("required_when"); ok {
		d.RequiredWhen = w.requiredWhen(n)
	}
	if n, ok := o.get("of"); ok {
		d.Of = w.columnWords(d.Name, n)
	}
}

// flagIn reads the true or false under key in o, false when o has no such key.
func (w *walker) flagIn(o *object, key string) bool {
	n, ok := o.get(key)
	return ok && w.flag(n, key)
}

// columnWords reads the of key of a column: a map from each choice word to its outcome.
func (w *walker) columnWords(column string, n *yaml.Node) []domain.ResultWord {
	words := w.object(n, "the words of column "+column, nil)
	if words == nil {
		return nil
	}
	var of []domain.ResultWord
	for _, word := range words.order {
		if outcome, ok := w.text(words.vals[word], "the outcome of "+strconv.Quote(word)); ok {
			of = append(of, domain.ResultWord{Word: word, Outcome: domain.Outcome(outcome)})
		}
	}
	return of
}

// requiredWhen reads {column: word}. A map of any other size is left empty for the domain to refuse, since it says
// what the form is.
func (w *walker) requiredWhen(n *yaml.Node) *domain.WhenDecl {
	r := w.object(n, "required_when", nil)
	if r == nil {
		return nil
	}
	if len(r.order) != 1 {
		return &domain.WhenDecl{}
	}
	column := r.order[0]
	word, ok := w.text(r.vals[column], "the word of required_when")
	if !ok {
		return nil
	}
	return &domain.WhenDecl{Column: column, Word: word}
}

// checkFrom reads check.from, the output and column whose choice words set the check.
func (w *walker) checkFrom(n *yaml.Node, nodes *declNodes) string {
	c := w.object(n, "check", []string{"from"})
	if c == nil {
		return ""
	}
	from := w.required(c, "from")
	if from == nil {
		return ""
	}
	nodes.from = keyOf(c, "from")
	text, ok := w.text(from, "check.from")
	if ok && text == "" {
		w.fail(from, "check.from is %q: write the output and its column, as cases.result", text)
	}
	return text
}
