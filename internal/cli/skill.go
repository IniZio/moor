package cli

import (
	"fmt"
	"strings"
)

// AgentTools are the tool names an agent signed in as a person gets from the portal's MCP server, in the order the
// manual lists them. A tool list the server sends is the last word; this names the ones the commands above mirror.
var AgentTools = []string{
	"task_list", "task_read", "task_start", "task_steer", "task_wait", "task_screen", "task_stop", "task_end",
	"ask_list", "ask_answer", "result_read",
	"box_list", "box_new", "box_start", "box_sleep", "box_delete",
}

// sshForms are the names ssh takes after moor login, each with the Box it enters.
const sshForms = `  ssh t<task>.moor           the first Box of task <task>
  ssh t<task>-<box>.moor     the Box <box> of task <task>
  ssh <name>.moor            your own held Box <name>`

// skill prints the manual an agent reads to drive moor: every command, taken whole from the usage text so that a
// command added there is in the manual, the ssh name forms and the agent tool names.
func skill(env Env, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("moor skill takes no argument\n%s", usage)
	}
	var b strings.Builder
	b.WriteString("moor: run and watch tasks, and use Boxes, from a terminal. Sign in once with moor login.\n\n")
	b.WriteString("Commands\n" + strings.TrimSpace(strings.ReplaceAll(usage, "usage: ", "       ")) + "\n\n")
	b.WriteString("Getting into a Box with ssh, after moor login has set ssh up\n" + sshForms + "\n\n")
	b.WriteString("Agent tools, when moor is connected as an MCP server\n  " + strings.Join(AgentTools, ", ") + "\n")
	if _, err := fmt.Fprint(env.Out, b.String()); err != nil {
		return fmt.Errorf("print the manual: %w", err)
	}
	return nil
}
