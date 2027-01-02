package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

type boxNewArgs struct {
	Name        string `json:"name,omitempty" jsonschema:"the new Box's name; left out, moor picks one"`
	SleepAfter  string `json:"sleep_after,omitempty" jsonschema:"how long the Box may sit idle before it sleeps, such as 30m or 2h, or 0 to never; left out, moor's default"`
	Repository  string `json:"repository,omitempty" jsonschema:"owner/name of a repository to check out in /workspace and set up while the Box is made; left out, the Box starts empty"`
	Host        string `json:"host,omitempty" jsonschema:"the host to make the Box on, by name; left out, the default host, or any when none is set"`
	WaitSeconds *int   `json:"wait_seconds,omitempty" jsonschema:"seconds to wait until it runs, 0 to 300; 240 when not given"`
}

type boxNamedArgs struct {
	Name string `json:"name" jsonschema:"the Box's name, or its id"`
}

type boxStartArgs struct {
	Name        string `json:"name" jsonschema:"the Box's name, or its id"`
	WaitSeconds *int   `json:"wait_seconds,omitempty" jsonschema:"seconds to wait until it runs, 0 to 300; 240 when not given"`
}

type boxListArgs struct {
	Name     string `json:"name,omitempty" jsonschema:"only Boxes whose name holds this text"`
	Everyone bool   `json:"everyone,omitempty" jsonschema:"true for other people's Boxes too"`
}

// addBoxTools gives a person's own agent a short list of the Boxes GET /api/boxes answers, and the Boxes they hold as the
// routes below /api/boxes serve them.
func (p personScope) addBoxTools(s *server, m *mcp.Server) {
	if s.deps.BoxList == nil {
		return
	}
	mcp.AddTool(m, &mcp.Tool{Name: "box_list", Description: "List your Boxes and those of tasks you started, as JSON; others counts those of other people. " +
		"The ssh field is the name box_exec takes; a Box without one cannot be entered."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in boxListArgs) (*mcp.CallToolResult, any, error) {
			ctx = p.in(ctx)
			rows, err := s.boxRows(ctx)
			if err != nil {
				return nil, nil, err
			}
			body, err := json.Marshal(briefList(rows, personOf(ctx), in))
			if err != nil {
				return nil, nil, fmt.Errorf("write the Box list: %w", err)
			}
			return toolText(string(body) + "\n"), nil, nil
		})
	if s.deps.HeldBoxes == nil {
		return
	}
	p.addHeldTools(s, m)
	if s.deps.Boxes != nil {
		s.addExecTools(m, p.execTarget(s), execDescriptions{
			"Run a command in a Box and wait up to wait_seconds. name is a Box's ssh field from box_list, or t41 for task 41's Box. " +
				"A sleeping Box of yours wakes first. A command still running gives an exec id for box_exec_wait and box_exec_kill.",
			"Wait again up to wait_seconds for an exec box_exec started to end, and show its output past after_bytes.",
			"Stop an exec box_exec started, with every process it started, and show how it ended.",
		})
	}
}

func (p personScope) addBoxNew(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "box_new", Description: "Make a computer that stays yours until you delete it. It sleeps after sleep_after idle and wakes when used. " +
		"With repository, it has that repository checked out and set up, as a task on it would. " +
		"Waits up to wait_seconds and answers in a sentence once the Box runs, or why it failed."},
		func(ctx context.Context, req *mcp.CallToolRequest, in boxNewArgs) (*mcp.CallToolResult, any, error) {
			ctx = p.in(ctx)
			name := strings.TrimSpace(in.Name)
			wait, why := s.boxWaitOf(in.WaitSeconds)
			if why != "" {
				return toolRefusal(why), nil, nil
			}
			var b domain.Box
			after, err := askedSleep(in.SleepAfter)
			if err == nil {
				b, err = s.makeHeld(ctx, newBoxAsk{name, after, strings.TrimSpace(in.Repository), strings.TrimSpace(in.Host)})
			}
			if err != nil {
				return boxAnswer(err, name, "")
			}
			return s.heldUp(ctx, req, b, wait)
		})
}

func (p personScope) addBoxStart(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "box_start", Description: "Wake your sleeping Box as it was, or wait for one still being made. Answers as box_new does."},
		func(ctx context.Context, req *mcp.CallToolRequest, in boxStartArgs) (*mcp.CallToolResult, any, error) {
			return s.startHeld(p.in(ctx), req, in)
		})
}

// startHeld wakes the caller's Box and waits for it. One being made or failed is not asked to start, which is refused: the
// wait says how it stands.
func (s *server) startHeld(ctx context.Context, req *mcp.CallToolRequest, in boxStartArgs) (*mcp.CallToolResult, any, error) {
	wait, why := s.boxWaitOf(in.WaitSeconds)
	if why != "" {
		return toolRefusal(why), nil, nil
	}
	b, err := s.ownHeld(ctx, in.Name)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return nil, nil, err
	}
	if b.State != domain.HeldBoxCreating && b.State != domain.HeldBoxFailed {
		if err := s.deps.HeldBoxes.StartHeldBox(ctx, personOf(ctx), in.Name); err != nil {
			return boxAnswer(err, in.Name, "")
		}
	}
	return s.heldUp(ctx, req, b, wait)
}

// askedSleep reads a sleep_after that is typed as a person types it, nil for none given.
func askedSleep(typed string) (*time.Duration, error) {
	if typed == "" {
		return nil, nil
	}
	after, err := domain.ParseSleepAfter(typed)
	return &after, err //nolint:wrapcheck // its error is the sentence a person reads
}

func (p personScope) addHeldTools(s *server, m *mcp.Server) {
	p.addBoxNew(s, m)
	p.addBoxStart(s, m)
	for _, c := range []struct {
		name, what, done string
		act              func(context.Context, domain.Person, string) error
	}{
		{"box_sleep", "Put your Box to sleep now, keeping its files; box_start wakes it. Answers one line.", "sleeps", s.deps.HeldBoxes.SleepHeldBox},
		{"box_delete", "Delete your Box for good, with everything in it. Answers one line.", "is deleted", s.deps.HeldBoxes.DeleteBox},
	} {
		mcp.AddTool(m, &mcp.Tool{Name: c.name, Description: c.what},
			func(ctx context.Context, _ *mcp.CallToolRequest, in boxNamedArgs) (*mcp.CallToolResult, any, error) {
				ctx = p.in(ctx)
				return boxAnswer(c.act(ctx, personOf(ctx), in.Name), in.Name, fmt.Sprintf("Box %s %s.\n", in.Name, c.done))
			})
	}
}

// boxAnswer is a tool's answer to a Box call that ended with err: the sentence the API refuses with, else done.
func boxAnswer(err error, name, done string) (*mcp.CallToolResult, any, error) {
	if _, why := boxRefusal(err, name); why != "" {
		return toolRefusal(why + "\n"), nil, nil
	}
	if errors.Is(err, domain.ErrNotFound) {
		return toolRefusal("You have no Box " + name + ".\n"), nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return toolText(done), nil, nil
}

// execTarget reads the name an exec tool takes as ssh does, and wakes an asleep Box of the caller for a command to run.
func (p personScope) execTarget(s *server) execResolver {
	return func(ctx context.Context, raw string, wait *int, op string) (execTarget, string, error) {
		ctx = p.in(ctx)
		door, err := s.enterable(ctx, raw)
		var refusal domain.BoxRefusal
		switch {
		case errors.Is(err, domain.ErrNotFound):
			return execTarget{}, noBoxWords(raw) + "\n", nil
		case errors.As(err, &refusal):
			return execTarget{}, string(refusal) + "\n", nil
		case err != nil:
			return execTarget{}, "", err
		}
		secs, why := execWaitOf(wait)
		if why != "" {
			return execTarget{}, why, nil
		}
		tg := execTarget{id: door.id, box: door.box, as: raw, wait: secs, used: func() {}}
		if door.held == nil {
			return tg, "", nil
		}
		b := *door.held
		tg.used = func() { s.deps.HeldBoxes.BoxUsed(ctx, b.Key) }
		if why, err := s.asleepExec(ctx, b, op); why != "" || err != nil {
			return execTarget{}, why, err
		}
		return tg, "", nil
	}
}

// asleepExec is why an exec tool's op cannot reach the held Box b while it sleeps: a wait or a kill, a start into a Box
// its owner put to sleep, or a host whose link no replica holds. A start goes on to the replica that holds the link, which wakes the Box.
func (s *server) asleepExec(ctx context.Context, b domain.Box, op string) (string, error) {
	switch {
	case b.State != domain.HeldBoxAsleep:
		return "", nil
	case op != "start" || !b.ReachWakes():
		return fmt.Sprintf(notRunning[domain.BoxAsleep], b.Name), nil
	}
	_, _, err := s.deps.Terms.TermHolder(ctx, b.Key)
	if _, why := s.heldUnreachable(ctx, b, err); why != "" {
		return why + "\n", nil
	}
	if err != nil {
		return "", fmt.Errorf("find the link of Box %s: %w", b.Name, err)
	}
	return "", nil
}
