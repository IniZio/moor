package web

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// BoxCommands keeps what was run in each held Box. EndBoxCommand leaves an end that is kept already, BoxCommands lists a
// Box's newest first, and BoxesUsed gives the newest command of each Box with one that runs or ended since then.
type BoxCommands interface {
	StartBoxCommand(ctx context.Context, key domain.TaskID, c domain.BoxCommand) error
	EndBoxCommand(ctx context.Context, e domain.BoxExec, phase domain.CommandPhase, code int, at time.Time) error
	BoxCommands(ctx context.Context, key domain.TaskID) ([]domain.BoxCommand, error)
	BoxesUsed(ctx context.Context, since time.Time) (map[domain.TaskID]domain.BoxCommand, error)
}

// commandBy is whose agent runs a command in a Box: a person's, or a task's.
type commandBy struct {
	person domain.Person
	task   domain.TaskID
}

// keepWithin bounds one write of what was run, which runs beside the command.
const keepWithin = 5 * time.Second

// besideCommand runs keep for the held Box tg reaches, apart from the command so that it can neither slow nor fail it.
func (s *server) besideCommand(ctx context.Context, tg execTarget, keep func(context.Context, domain.TaskID) error) <-chan struct{} {
	done := make(chan struct{})
	if s.deps.BoxCommands == nil {
		close(done)
		return done
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), keepWithin)
	go func() {
		defer close(done)
		defer cancel()
		key := s.seatKeyOf(ctx, tg.id)
		if !domain.IsHeldBox(key) {
			return
		}
		if err := keep(ctx, key); err != nil {
			slog.Warn("a command of a held Box not kept", "box", key, "err", err)
		}
	}()
	return done
}

func (s *server) commandStarted(ctx context.Context, req *mcp.CallToolRequest, tg execTarget, n int, command string, at time.Time) <-chan struct{} {
	c := domain.BoxCommand{N: n, By: tg.by.person, Task: tg.by.task, Command: commandLine(command), StartedAt: at}
	if c.Task == "" {
		c.Client = clientOf(req)
	}
	return s.besideCommand(ctx, tg, func(ctx context.Context, key domain.TaskID) error {
		return s.deps.BoxCommands.StartBoxCommand(ctx, key, c)
	})
}

// commandSeen keeps the end a wait or a kill saw, once the command's start is kept.
func (s *server) commandSeen(ctx context.Context, tg execTarget, a execAsk, got wire.BoxExecResult) {
	phase := domain.CommandEnded
	switch {
	case got.Gone:
		phase = domain.CommandGone
	case !got.Ended:
		return
	case a.Op == "kill":
		phase = domain.CommandKilled
	}
	at := time.Now()
	s.besideCommand(ctx, tg, func(ctx context.Context, key domain.TaskID) error {
		if tg.kept != nil {
			<-tg.kept
		}
		return s.deps.BoxCommands.EndBoxCommand(ctx, domain.BoxExec{Key: key, N: a.N}, phase, got.ExitCode, at)
	})
}

// clientNames are the agents a person knows by another name than the one they tell moor.
var clientNames = map[string]string{
	"claude-code": "Claude Code", "claude-ai": "Claude", "codex-mcp-client": "Codex", "codex_cli_rs": "Codex",
	"cursor-vscode": "Cursor", "cursor": "Cursor", "opencode": "OpenCode", "gemini-cli-mcp-client": "Gemini CLI",
}

// maxClient bounds a client's own name.
const maxClient = 40

// clientOf is the name the calling agent gives itself. An agent on a protocol before 2026-07-28 names itself only as it
// connects, which no later request carries, so its User-Agent is read where moor knows the product it names.
func clientOf(req *mcp.CallToolRequest) string {
	if i := req.ClientInfo(); i != nil && i.Name != "" {
		r := []rune(commandLine(i.Name))
		return string(r[:min(len(r), maxClient)])
	}
	if req.Extra == nil {
		return ""
	}
	product, _, _ := strings.Cut(req.Extra.Header.Get("User-Agent"), "/")
	if _, ok := clientNames[strings.ToLower(product)]; !ok {
		return ""
	}
	return product
}

// agentWords names whose agent ran c, without the person.
func agentWords(c domain.BoxCommand) string {
	if c.Task != "" {
		return "Task " + string(c.Task)
	}
	if name, ok := clientNames[strings.ToLower(c.Client)]; ok {
		return name
	}
	if c.Client != "" {
		return c.Client
	}
	return "An agent"
}

// usedLately is how long after its last command an agent still counts as using a Box, as it thinks between two.
const usedLately = 5 * time.Minute

// boxesUsed is, for each held Box in use, who uses it. A failed read shows none.
func (s *server) boxesUsed(ctx context.Context) map[domain.TaskID]string {
	if s.deps.BoxCommands == nil {
		return nil
	}
	used, err := s.deps.BoxCommands.BoxesUsed(ctx, s.now().Add(-usedLately))
	if err != nil {
		slog.Warn("the Boxes in use not read", "err", err)
	}
	out := make(map[domain.TaskID]string, len(used))
	for key, c := range used {
		out[key] = agentWords(c) + " is using it"
	}
	return out
}

// commandRow is one command that ended in the Box. Command is empty for a reader who may not enter the Box.
type commandRow struct {
	Command, Who, When, Took, Result, Kind string
}

// shownCommands is how many ended commands the page lists.
const shownCommands = 10

// heldCommands are the kept commands of the held Box of key, newest first, without their text unless sees, which says
// the reader may enter the Box. A failed read shows none.
func (s *server) heldCommands(ctx context.Context, key domain.TaskID, sees bool) []domain.BoxCommand {
	if s.deps.BoxCommands == nil {
		return nil
	}
	all, err := s.deps.BoxCommands.BoxCommands(ctx, key)
	if err != nil {
		slog.Warn("the commands of a held Box not read", "box", key, "err", err)
		return nil
	}
	if !sees {
		for i := range all {
			all[i].Command = ""
		}
	}
	return all
}

// ranWords names who ran each of all to the reader.
func (s *server) ranWords(ctx context.Context, all []domain.BoxCommand) []string {
	people := make([]domain.Person, len(all))
	for i, c := range all {
		people[i] = c.By
	}
	names, out := s.namesOf(ctx, people...), make([]string, len(all))
	for i, c := range all {
		switch {
		case c.Task != "":
			out[i] = agentWords(c)
		case c.By == personOf(ctx):
			out[i] = agentWords(c) + " for you"
		default:
			out[i] = agentWords(c) + " for " + names.label(c.By)
		}
	}
	return out
}

// commandsHere is a row for each of all that runs, then one for each who ran one lately and runs none now. The task
// agent has a row of its own, so it gets none of the latter.
func commandsHere(all []domain.BoxCommand, who []string, agent domain.TaskID, now time.Time) []hereRow {
	var rows []hereRow
	listed := map[string]bool{agentWords(domain.BoxCommand{Task: agent}): agent != ""}
	for i, c := range all {
		if c.Phase == domain.CommandRunning {
			rows = append(rows, hereRow{Who: who[i], Through: c.Command, State: "since " + when(c.StartedAt), Kind: "working"})
			listed[who[i]] = true
		}
	}
	for i, c := range all {
		if !listed[who[i]] && !c.EndedAt.Before(now.Add(-usedLately)) {
			rows = append(rows, hereRow{Who: who[i], Through: c.Command, State: "last ran " + when(c.EndedAt), Kind: "queued"})
			listed[who[i]] = true
		}
	}
	return rows
}

// endedCommands are the newest shownCommands of all that ended.
func endedCommands(all []domain.BoxCommand, who []string) []commandRow {
	var rows []commandRow
	for i, c := range all {
		if c.Phase != domain.CommandRunning && len(rows) < shownCommands {
			rows = append(rows, endedRow(c, who[i]))
		}
	}
	return rows
}

func endedRow(c domain.BoxCommand, who string) commandRow {
	r := commandRow{Command: c.Command, Who: who, When: when(c.StartedAt), Took: words(c.EndedAt.Sub(c.StartedAt)), Result: "passed", Kind: "done"}
	switch {
	case c.Phase == domain.CommandKilled:
		r.Result, r.Kind = "stopped", "closed"
	case c.Phase != domain.CommandEnded:
		r.Result, r.Kind = "lost", "closed"
	case c.Code == domain.ExecCodeUnknown:
		r.Result, r.Kind = "no exit code", "closed"
	case c.Code != 0:
		r.Result, r.Kind = "exit "+strconv.Itoa(c.Code), "failed"
	}
	return r
}
