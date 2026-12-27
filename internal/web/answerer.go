package web

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
)

// Answerer is the run page's answer route for a surface outside the web: the same answer, the same typing of it to the
// agent, as the page and the person tools use.
type Answerer struct{ s *server }

// NewAnswerer is the answerer over the portal's parts, as New takes them.
func NewAnswerer(cfg Config, deps Deps) *Answerer { return &Answerer{s: newServer(cfg, deps)} }

// Answer answers ask of the task as by and types the answer to its agent, as the run page's answer route does.
func (a *Answerer) Answer(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error) {
	return a.s.answer(ctx, id, ask, answer, by, sight)
}
