package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// withTool adds to the desk variables of env the tool server the task's own repository declares, as its locked spec
// says: its name, and the line the Box runs from the work tree. A repository on the read list or a submodule never
// adds one, and a task whose repository declares none gets env as it is, so its desk starts no Box.
func withTool(env func(context.Context, domain.Task) []wire.EnvVar, spec func(context.Context, domain.Task) (domain.RepoSpec, error), log *slog.Logger) func(context.Context, domain.Task) []wire.EnvVar {
	return func(ctx context.Context, t domain.Task) []wire.EnvVar {
		out := env(ctx, t)
		s, err := spec(ctx, t)
		if err != nil {
			log.Warn("declared tool", "task", t.ID, "err", err)
			return out
		}
		for _, tool := range s.Tools {
			out = append(out, wire.EnvVar{Name: domain.ToolEnv, Value: tool.Name}, wire.EnvVar{Name: domain.ToolRunEnv, Value: domain.ToolLine(t.BoxDir(), tool)})
		}
		return out
	}
}

// toolNotes writes the note of a declared tool server that did not start on its task.
type toolNotes struct {
	tokens tokens
	db     *store.Store
	tasks  *task.Service
	log    *slog.Logger
}

func newToolNotes(cfg config, db *store.Store, tasks *task.Service) toolNotes {
	return toolNotes{tokens: newTokens(cfg.secretKey), db: db, tasks: tasks, log: slog.Default()}
}

func (n toolNotes) ToolNotStarted(ctx context.Context, id domain.TaskID, token, name, why string) error {
	if !n.tokens.VerifyTask(id, token) {
		return domain.ErrBadToken
	}
	if err := domain.CheckTool(domain.Tool{Name: name, Run: "-"}); err != nil {
		return err //nolint:wrapcheck // the web answers a bad name as a bad request
	}
	t, err := n.db.Load(ctx, id)
	if err != nil {
		return err //nolint:wrapcheck // the web branches on domain.ErrNotFound
	}
	_, err = n.tasks.Report(ctx, id, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.ToolNotStarted(name, why)})
	if err != nil && !errors.Is(err, domain.ErrRefused) {
		return fmt.Errorf("note the tool of task %s: %w", id, err)
	}
	return nil
}
