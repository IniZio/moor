package runner

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

const (
	// ToolsLate details the prompt's note when its deadline typed it before the moor tools were listed.
	ToolsLate = "the agent had not listed the moor tools yet"
	// PromptFile holds a prompt a paste cannot carry, and PromptFileLine is what is typed in its place.
	PromptFile        = "/share/prompt.md"
	PromptFileLine    = "Your task is in " + PromptFile + ". Read it and do what it says."
	// ResumedFile is there when the harness took up the conversation of an earlier launch, which has its prompt.
	ResumedFile       = "/desk/resumed"
	defaultPromptWait = 20 * time.Second
	maxPaste          = 32 << 10
)

// pending is a started session's prompt until it is let go, when done closes.
type pending struct {
	fence wire.Fence
	text  string
	done  chan struct{}
}

// pasteable says whether a paste carries text as one message: no control character but newline, which could end the
// paste, press a key or, as a tab in grok, turn into spaces, and no first character a harness reads as a command.
func pasteable(text string) bool {
	if len(text) > maxPaste || strings.ContainsFunc(text, func(c rune) bool { return unicode.IsControl(c) && c != '\n' }) {
		return false
	}
	t := strings.TrimLeft(text, " \n")
	return t != "" && !strings.ContainsRune("/!#", rune(t[0]))
}

// holdPrompt holds the prompt of the session s started, written to PromptFile first when a paste cannot carry it.
func (r *Runner) holdPrompt(ctx context.Context, j *job, s wire.TaskStart) error {
	text := s.Prompt
	if !pasteable(text) {
		if err := r.cfg.Sessions.Put(ctx, s.Task, PromptFile, text); err != nil {
			return fmt.Errorf("runner: write the prompt of %s: %w", s.Task, err)
		}
		text = PromptFileLine
	}
	p := &pending{fence: s.Fence, text: text, done: make(chan struct{})}
	j.typing.Lock()
	if j.prompt != nil {
		close(j.prompt.done)
	}
	j.held, j.prompt = nil, p
	r.saveHeld(j, s.Task)
	j.typing.Unlock()
	r.awaitTools(j, p)
	r.meet(j, s.Task)
	return nil
}

// awaitTools lets p go at its deadline unless its launch's tools were listed first.
func (r *Runner) awaitTools(j *job, p *pending) {
	wait := r.cfg.PromptWait
	if wait == 0 {
		wait = defaultPromptWait
	}
	r.wg.Go(func() {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-t.C:
			r.letGo(r.ctx, j, p.fence.Task, p, true)
		case <-p.done:
		case <-r.ctx.Done():
		}
	})
}

// termTools records the launch whose tools were listed; of the replicas that saw the listing, only the first finds the prompt held.
func (r *Runner) termTools(st Stream) error {
	var q wire.TermTools
	if err := decode(st, &q); err != nil {
		return err
	}
	if err := r.hasDesk(q.Task); err != nil {
		return err
	}
	j := r.job(q.Task)
	j.typing.Lock()
	j.listed = max(j.listed, q.Run)
	j.typing.Unlock()
	r.meet(j, q.Task)
	return reply(st, struct{}{})
}

// meet lets the held prompt go once its launch's tools are listed, whichever of the two came first.
func (r *Runner) meet(j *job, task string) {
	j.typing.Lock()
	p := j.prompt
	met := p != nil && j.listed == p.fence.Run
	j.typing.Unlock()
	if met {
		r.letGo(r.ctx, j, task, p, false)
	}
}

// letGo puts the held prompt p ahead of the held lines and types them, unless another let it go first. A launch that
// resumed its conversation gets only the lines: the prompt is typed once per conversation.
func (r *Runner) letGo(ctx context.Context, j *job, task string, p *pending, late bool) {
	j.typing.Lock()
	if j.prompt != p {
		j.typing.Unlock()
		return
	}
	close(p.done)
	j.prompt = nil
	resumed, err := r.cfg.Sessions.Resumed(ctx, task)
	if err != nil {
		r.cfg.Log.Warn("read whether the harness resumed, so type the prompt", "task", task, "err", err)
	}
	if !resumed {
		j.held = append([]string{p.text}, j.held...)
	}
	r.saveHeld(j, task)
	j.typing.Unlock()
	r.typeHeld(ctx, j, task)
	note := domain.PhasePrompt
	if late {
		note = domain.NoteText(domain.PhasePrompt, ToolsLate)
	}
	r.send(j, p.fence, note)
}
