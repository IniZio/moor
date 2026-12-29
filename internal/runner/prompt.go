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
	// PromptFile holds the task's prompt as given, and PromptFileLine is typed in its place when a paste cannot carry it.
	PromptFile     = domain.PromptFile
	PromptFileLine = "Your task is in " + PromptFile + ". Read it and do what it says."
	// RestartLine is typed in place of the prompt to every launch of the task's harness after the first, and RestartNote
	// details its note. It serves tasks on desk images from before the ask tool.
	RestartLine = "[desk] The session restarted. The task's prompt is in " + PromptFile + ". If you were waiting on ask, run the same ask command again; otherwise carry on with the task."
	RestartNote = "the restart line, to a later launch"
	// HandoverFile holds the written summary of the conversation so far in the desk of a task that starts again after
	// its containers were removed, and ReopenLine is typed in place of its prompt, with the line that reopened it after.
	HandoverFile = "/share/handover.md"
	ReopenLine   = "[desk] This task was reopened after it ended. The conversation so far is in " + HandoverFile + ". Read it first; files that were never pushed are gone."
	// RevivedLine is typed in place of the prompt to a revived harness that keeps no session of its own.
	RevivedLine = "[desk] The machine restarted, and your session could not be resumed. The conversation so far is in " + HandoverFile + ". Read it first; your files are as they were, and every process stopped."
	// LaunchLabel is the session's label the desk's wrapper sets to each launch of the harness it starts.
	LaunchLabel = "moor.launch"
	// HarnessLabel is the session's label its start sets to the launcher's name, which outlives the runner.
	HarnessLabel      = "moor.harness"
	defaultPromptWait = 20 * time.Second
	maxPaste          = 32 << 10
)

// typedPrompt is the task's prompt as the runner types it: text to the task's first launch, RestartLine to each one
// after, done naming the launch that got its line last.
type typedPrompt struct {
	text string
	done string
}

// waiting tells whether the launch the session runs, or the one a live session is yet to run, waits for its line, under
// typing.
func (j *job) waiting() bool {
	return j.prompt != nil && !j.ended && (j.launch == "" || j.prompt.done != j.launch)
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

// keepPrompt keeps the task's prompt before its session starts, so a runner that dies after still types it, and
// writes it as given to PromptFile. A prompt kept before is kept as it is. CRLF line ends are typed as LF.
func (r *Runner) keepPrompt(ctx context.Context, j *job, s wire.TaskStart) error {
	r.loadHeld(j, s.Fence)
	text := strings.ReplaceAll(s.Prompt, "\r\n", "\n")
	switch {
	case s.Handover != "":
		text = LaunchPrompt(s)
	case !pasteable(text):
		text = PromptFileLine
	}
	j.typing.Lock()
	if j.prompt == nil {
		j.prompt = &typedPrompt{text: text}
		r.saveHeld(j, s.Task)
	}
	j.typing.Unlock()
	if err := r.cfg.Sessions.Put(ctx, s.Task, PromptFile, s.Prompt); err != nil {
		return fmt.Errorf("runner: write the prompt of %s: %w", s.Task, err)
	}
	return nil
}

// keepStart keeps what the start gives the session before it runs: the prompt it types, the summary of the conversation
// it carries, and the lines held for it.
func (r *Runner) keepStart(ctx context.Context, j *job, s wire.TaskStart) error {
	if s.TypePrompt && (s.Prompt != "" || s.Handover != "") {
		if err := r.keepPrompt(ctx, j, s); err != nil {
			return err
		}
	}
	if err := r.keepHandover(ctx, s); err != nil {
		return err
	}
	r.keepHeld(j, s)
	return nil
}

// LaunchPrompt is the prompt a harness that takes it at launch gets: the task's, or for a task that starts again after
// its containers were removed the line that sends it to the summary of its conversation, or ResumeLine when its saved
// session was put back. A revive gets RevivedLine when it carries a summary, and nothing otherwise.
func LaunchPrompt(s wire.TaskStart) string {
	switch {
	case s.Revive && s.Handover != "":
		return RevivedLine
	case s.Revive:
		return ""
	case s.Session != nil:
		return ResumeLine
	case s.Handover != "":
		return ReopenLine
	}
	return s.Prompt
}

// keepHandover writes the summary of the conversation a start carries to HandoverFile, before the agent starts. A start
// that cannot write it fails, as one without it would say to the person that the agent read what it did not.
func (r *Runner) keepHandover(ctx context.Context, s wire.TaskStart) error {
	if s.Handover == "" {
		return nil
	}
	if err := r.cfg.Sessions.Put(ctx, s.Task, HandoverFile, s.Handover); err != nil {
		return fmt.Errorf("runner: write the summary of the conversation of %s: %w", s.Task, err)
	}
	return nil
}

// opening is line with the held lines after it, each after a blank line, as one prompt the agent answers in the turn it
// starts. A held line the paste cannot carry with them stays after it, with the lines behind it.
func opening(line string, held []heldLine) []heldLine {
	o := heldLine{Text: line}
	for len(held) > 0 && pasteable(o.Text+"\n\n"+held[0].Text) {
		o.Text += "\n\n" + held[0].Text
		o.With = append(o.With, held[0].ids()...)
		held = held[1:]
	}
	return append([]heldLine{o}, held...)
}

// awaitTools types launch's line at its deadline from the launch's start, unless its tools were listed first.
func (r *Runner) awaitTools(j *job, launch string) {
	wait := r.cfg.PromptWait
	if wait == 0 {
		wait = defaultPromptWait
	}
	r.wg.Go(func() {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-t.C:
			r.letGo(r.ctx, j, launch, true)
		case <-r.ctx.Done():
		}
	})
}

// termTools records the launch whose tools were listed; of the replicas that saw the listing, only the first finds its line held.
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
	r.meet(j)
	return reply(st, struct{}{})
}

// meet types the line of the launch the session runs once that launch's tools are listed, whichever came first.
func (r *Runner) meet(j *job) {
	j.typing.Lock()
	launch := j.launch
	met := j.waiting() && launch != "" && j.listed == launch
	j.typing.Unlock()
	if met {
		r.letGo(r.ctx, j, launch, false)
	}
}

// letGo puts launch's line ahead of the held lines, folded into it, and types them, unless the line went already or the session runs
// another launch: the prompt to the task's first launch, RestartLine to each later one.
func (r *Runner) letGo(ctx context.Context, j *job, launch string, late bool) {
	j.typing.Lock()
	p := j.prompt
	if p == nil || p.done == launch || j.launch != launch {
		j.typing.Unlock()
		return
	}
	if p.done == revivedLaunch {
		p.done = launch
		r.saveHeld(j, j.task)
		j.typing.Unlock()
		r.typeHeld(ctx, j, j.task)
		return
	}
	line, note := p.text, domain.PhasePrompt
	if p.done != "" {
		line, note = RestartLine, domain.NoteText(domain.PhasePrompt, RestartNote)
	} else if late {
		note = domain.NoteText(domain.PhasePrompt, ToolsLate)
	}
	p.done = launch
	j.held = opening(line, j.held)
	r.saveHeld(j, j.task)
	j.typing.Unlock()
	r.typeHeld(ctx, j, j.task)
	r.mu.Lock()
	f := j.watching
	r.mu.Unlock()
	r.send(j, f, note)
}

// launched records the launch of the harness the session shows, as the desk's wrapper labels it, and starts the
// deadline of its line. A launch is replaced only by another, as a label the agent clears names none; a finished
// session's is over.
func (r *Runner) launched(j *job, s SessionState) {
	j.typing.Lock()
	launch := j.launch
	j.ended = s.State == wire.SessionFinished
	switch {
	case j.ended:
		launch = ""
	case s.Launch != "":
		launch = s.Launch
	}
	changed := launch != j.launch
	j.launch = launch
	due := changed && launch != "" && j.waiting()
	j.typing.Unlock()
	if due {
		r.awaitTools(j, launch)
	}
	if changed {
		r.meet(j)
	}
}
