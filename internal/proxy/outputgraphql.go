package proxy

import (
	"encoding/json"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/IniZio/moor/internal/domain"
)

// gqlPayload is the part of a mutation's payload an output reads, in the shapes gh asks for: createPullRequest and the
// ready and draft marks answer a pullRequest, createIssue an issue, and addComment a commentEdge.
type gqlPayload struct {
	PullRequest *gqlNode `json:"pullRequest"`
	Issue       *gqlNode `json:"issue"`
	CommentEdge *struct {
		Node *gqlNode `json:"node"`
	} `json:"commentEdge"`
}

type gqlNode struct {
	ID      string `json:"id"`
	URL     string `json:"url"`
	Title   string `json:"title"`
	IsDraft bool   `json:"isDraft"`
}

// gqlInput is what a mutation's input variable says of the output, which gh's answers leave out.
type gqlInput struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Draft bool   `json:"draft"`
}

// graphQLReading reads the root mutations that make an output from GitHub's answer, each under its alias. body is
// the request the judge passed.
func (p *Proxy) graphQLReading(body []byte) reading {
	op, doc, vars, why := readOperation(body)
	if why != "" || op.Operation != ast.Mutation {
		return nil
	}
	fields, err := rootFields(doc, op.SelectionSet, map[string]bool{})
	if err != nil {
		return nil
	}
	var reads []func(map[string]json.RawMessage) []domain.OutputData
	for _, f := range fields {
		if read := p.mutationReading(f.Name, inputOf(f, vars)); read != nil {
			reads = append(reads, underKey(f, read))
		}
	}
	if len(reads) == 0 {
		return nil
	}
	return readData(reads)
}

func readData(reads []func(map[string]json.RawMessage) []domain.OutputData) reading {
	return func(answer []byte) []domain.OutputData {
		var a struct {
			Data map[string]json.RawMessage `json:"data"`
		}
		var out []domain.OutputData
		if json.Unmarshal(answer, &a) == nil {
			for _, read := range reads {
				out = append(out, read(a.Data)...)
			}
		}
		return out
	}
}

func underKey(f *ast.Field, read func(gqlPayload) []domain.OutputData) func(map[string]json.RawMessage) []domain.OutputData {
	key := f.Alias
	if key == "" {
		key = f.Name
	}
	return func(data map[string]json.RawMessage) []domain.OutputData {
		var pl gqlPayload
		if json.Unmarshal(data[key], &pl) != nil {
			return nil
		}
		return read(pl)
	}
}

func (p *Proxy) mutationReading(name string, in gqlInput) func(gqlPayload) []domain.OutputData {
	switch name {
	case "createPullRequest":
		return p.pullCreated(in)
	case "createIssue":
		return issueCreated(in)
	case "addComment":
		return commentAdded(in)
	case "markPullRequestReadyForReview":
		return p.redraft(false)
	case "convertPullRequestToDraft":
		return p.redraft(true)
	}
	return nil
}

func (p *Proxy) pullCreated(in gqlInput) func(gqlPayload) []domain.OutputData {
	return func(pl gqlPayload) []domain.OutputData {
		n := pl.PullRequest
		if n == nil || n.URL == "" {
			return nil
		}
		d := domain.OutputData{Kind: domain.OutputPullRequest, URL: n.URL, Title: orText(in.Title, n.Title), Draft: in.Draft || n.IsDraft}
		p.remember(n.ID, d)
		return []domain.OutputData{d}
	}
}

func issueCreated(in gqlInput) func(gqlPayload) []domain.OutputData {
	return func(pl gqlPayload) []domain.OutputData {
		if n := pl.Issue; n != nil && n.URL != "" {
			return []domain.OutputData{{Kind: domain.OutputIssue, URL: n.URL, Title: orText(in.Title, n.Title)}}
		}
		return nil
	}
}

func commentAdded(in gqlInput) func(gqlPayload) []domain.OutputData {
	return func(pl gqlPayload) []domain.OutputData {
		if e := pl.CommentEdge; e != nil && e.Node != nil && e.Node.URL != "" {
			return []domain.OutputData{{Kind: domain.OutputComment, URL: e.Node.URL, Title: firstLine(in.Body)}}
		}
		return nil
	}
}

func (p *Proxy) redraft(draft bool) func(gqlPayload) []domain.OutputData {
	return func(pl gqlPayload) []domain.OutputData {
		if n := pl.PullRequest; n != nil {
			return p.redrafted(n.ID, n.URL, draft)
		}
		return nil
	}
}

// inputOf reads the field's input argument when it is a variable, as gh sends it. Written inline, it says nothing.
func inputOf(f *ast.Field, vars map[string]json.RawMessage) gqlInput {
	var in gqlInput
	if arg := f.Arguments.ForName("input"); arg != nil && arg.Value != nil && arg.Value.Kind == ast.Variable {
		_ = json.Unmarshal(vars[arg.Value.Raw], &in)
	}
	return in
}

func orText(text, fallback string) string {
	if text == "" {
		return fallback
	}
	return text
}
