package shadowforge

import (
	"cmp"
	"errors"
	"slices"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"
)

// resolver is a field that takes arguments, or does a write: it answers the field's value.
type resolver func(args map[string]any) (any, error)

// gql is one parsed request: its operation, root selections and named fragments.
type gql struct {
	op   ast.Operation
	root ast.SelectionSet
	doc  *ast.QueryDocument
	vars map[string]any
}

// parseGQL reads one operation of the GraphQL that gh and the GitHub clients send. It reports false for text it cannot parse.
func parseGQL(query string, vars map[string]any) (*gql, bool) {
	doc, err := parser.ParseQuery(&ast.Source{Input: query})
	if err != nil || len(doc.Operations) == 0 {
		return nil, false
	}
	op := doc.Operations[0]
	return &gql{op: op.Operation, root: op.SelectionSet, doc: doc, vars: vars}, true
}

// project answers sels from v, calling each resolver it meets with the field's arguments.
func (g *gql) project(v any, sels ast.SelectionSet) (any, error) {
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

func (g *gql) fill(out, obj map[string]any, sels ast.SelectionSet) error {
	for _, s := range sels {
		if err := g.one(out, obj, s); err != nil {
			return err
		}
	}
	return nil
}

func (g *gql) one(out, obj map[string]any, s ast.Selection) error {
	switch s := s.(type) {
	case *ast.FragmentSpread:
		if def := g.doc.Fragments.ForName(s.Name); def != nil {
			return g.fill(out, obj, def.SelectionSet)
		}
	case *ast.InlineFragment:
		if typ := obj["__typename"]; s.TypeCondition == "" || typ == nil || typ == s.TypeCondition {
			return g.fill(out, obj, s.SelectionSet)
		}
	case *ast.Field:
		return g.field(out, obj, s)
	}
	return nil
}

// args reads a field's arguments, variables filled in. The query has no schema, so ast.Field.ArgumentMap cannot.
func (g *gql) args(f *ast.Field) map[string]any {
	m := map[string]any{}
	for _, a := range f.Arguments {
		m[a.Name], _ = a.Value.Value(g.vars)
	}
	return m
}

func (g *gql) field(out, obj map[string]any, f *ast.Field) error {
	v := obj[f.Name]
	if r, ok := v.(resolver); ok {
		var err error
		if v, err = r(g.args(f)); err != nil {
			var denied *noAccess
			if errors.As(err, &denied) {
				denied.field, denied.line, denied.col = cmp.Or(f.Alias, f.Name), f.Position.Line, f.Position.Column
			}
			return err
		}
	}
	p, err := g.project(v, f.SelectionSet)
	out[cmp.Or(f.Alias, f.Name)] = p
	return err
}

// rootNames are the names of the operation's top-level fields.
func (g *gql) rootNames() []string {
	var names []string
	for _, s := range g.root {
		if f, ok := s.(*ast.Field); ok {
			names = append(names, f.Name)
		}
	}
	return slices.Compact(names)
}
