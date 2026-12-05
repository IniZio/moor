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
	PromptFile     = "/share/prompt.md"
	PromptFileLine = "Your task is in " + PromptFile + ". Read it and do what it says."
	// ResumedFile is there when the harness took up the conversation of an earlier launch, which has its prompt.
	ResumedFile = "/desk/resumed"
	// LaunchLabel is the session's label the desk's wrapper sets to each launch of the harness it starts.
	LaunchLabel       = "moor.launch"
	defaultPromptWait = 20 * time.Second
	maxPaste          = 32 << 10
)

// pending is a launch's prompt, held until it is let go, when done closes and typed is set.
type pending struct {
	fence wire.Fence
	text  string
	typed bool
	done  chan struct{}
}

// waiting tells whether a launch's prompt is held, under typing.
func (j *job) waiting() bool { return j.prompt != nil && !j.prompt.typed }

// pasteable says whether a paste carries text as one message: no control character but newline, which could end the
// paste, press a key or, as a tab in grok, turn into spaces, and no first character a harness reads as a command.
func pasteable(text string) bool {
	if len(text) > maxPaste || strings.ContainsFunc(text, func(c rune) bool { return unicode.IsControl(c) && c != '\n' }) {
		return false
	}
	t := strings.TrimLeft(text, " \n")
	return t != "" && !strings.ContainsRune("/!#", rune(t[0]))
}

// keepPrompt holds the prompt of the launch s before its session starts, so a runner that dies after keeps it, and
// writes it to PromptFile when a paste cannot carry it. A prompt held or typed for the launch before is kept as it is.
// CRLF line ends are typed as LF.
func (r *Runner) keepPrompt(ctx context.Context, j *job, s wire.TaskStart) error {
	r.loadHeld(j, s.Fence)
	text := strings.ReplaceAll(s.Prompt, "\r\n", "\n")
	paste := pasteable(text)
	if !paste {
		text = PromptFileLine
	}
	j.typing.Lock()
	if j.prompt == nil || j.prompt.fence.Run != s.Run {
		if j.prompt != nil && !j.prompt.typed {
			close(j.prompt.done)
		}
		j.held, j.prompt = nil, &pending{fence: s.Fence, text: text, done: make(chan struct{})}
		r.saveHeld(j, s.Task)
	}
	j.typing.Unlock()
	if !paste {
		if err := r.cfg.Sessions.Put(ctx, s.Task, PromptFile, s.Prompt); err != nil {
			return fmt.Errorf("runner: write the prompt of %s: %w", s.Task, err)
		}
	}
	return nil
}

// awaitTools lets p go at its deadline from the start of launch, unless launch's tools were listed first.
func (r *Runner) awaitTools(j *job, p *pending, launch string) {
	wait := r.cfg.PromptWait
	if wait == 0 {
		wait = defaultPromptWait
	}
	r.wg.Go(func() {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-t.C:
			r.letGo(r.ctx, j, p, launch, true)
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
	j.listed = q.Launch
	j.typing.Unlock()
	r.meet(j, q.Task)
	return reply(st, struct{}{})
}

// meet lets the held prompt go once the session's launch is the one whose tools were listed, whichever came first.
func (r *Runner) meet(j *job, task string) {
	j.typing.Lock()
	p := j.prompt
	launch := j.launch
	met := j.waiting() && launch != "" && j.listed == launch
	j.typing.Unlock()
	if met {
		r.letGo(r.ctx, j, p, launch, false)
	}
}

// letGo puts the held prompt p ahead of the held lines and types them, unless another let it go first or the session
// runs a launch other than launch. A launch that resumed its conversation gets only the lines: the prompt is typed once
// per conversation.
func (r *Runner) letGo(ctx context.Context, j *job, p *pending, launch string, late bool) {
	task := p.fence.Task
	j.typing.Lock()
	if j.prompt != p || p.typed || j.launch != launch {
		j.typing.Unlock()
		return
	}
	close(p.done)
	p.typed = true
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

// launched records the launch of the harness the session shows, as the desk's wrapper labels it, and starts the
// deadline of a prompt held for it.
func (r *Runner) launched(j *job, task, launch string) {
	j.typing.Lock()
	changed := launch != j.launch
	j.launch = launch
	p := j.prompt
	due := changed && launch != "" && j.waiting()
	j.typing.Unlock()
	if due {
		r.awaitTools(j, p, launch)
	}
	if changed {
		r.meet(j, task)
	}
}
