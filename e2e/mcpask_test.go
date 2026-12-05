package e2e

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

type askReply struct {
	ID       int64  `json:"id"`
	Text     string `json:"text"`
	Answer   string `json:"answer"`
	Delivery string `json:"delivery"`
}

// A stand-in calling the ask tool twice in a row keeps one ask and holds the task waiting; a person's answer on the
// task's API comes to the stand-in's terminal as one prefixed line, and the task runs again.
func TestTheAskToolsAnswerArrivesInTheStandInsTerminal(t *testing.T) {
	l := newLazyTask(t, lazyOpts{})
	desk := l.name("desk")
	args := map[string]any{"question": "Which greeting?", "options": []string{"hello", "howdy"}}
	got := playTools(t, desk, call("ask", args)+call("ask", args)+"wait moor answer to ask\n"+held, 2)
	wantText(t, "ask", got[0], `^Asked as ask \d+\. A person answers it on the task page; the answer arrives as a message that starts "moor answer to ask \d+:"`)
	if got[0].text != got[1].text {
		t.Errorf("the same ask answered %q, then %q", got[0].text, got[1].text)
	}
	var list struct {
		Asks []askReply `json:"asks"`
	}
	l.pt.call(t, "GET", "/api/tasks/"+string(l.id)+"/asks", nil, &list)
	if len(list.Asks) != 1 || list.Asks[0].Text != "Which greeting?" {
		t.Fatalf("asks %+v, want the one question", list.Asks)
	}
	eventually(t, time.Minute, "the task waiting", taskIs(t, l.db, l.id, domain.Waiting))
	id := strconv.FormatInt(list.Asks[0].ID, 10)
	var answered askReply
	l.pt.call(t, "POST", "/api/tasks/"+string(l.id)+"/asks/"+id+"/answer", map[string]string{"answer": "howdy\nplease"}, &answered)
	if answered.Delivery != "delivered" || answered.Answer != "howdy\nplease" {
		t.Errorf("answered %+v, want it kept and delivered", answered)
	}
	eventually(t, time.Minute, "the stand-in heard the answer", func() bool {
		played, _ := runCmd("docker", "exec", desk, "cat", "/desk/play.out")
		return strings.Contains(played, "heard moor answer to ask")
	})
	if s := screen(t, l.pt, l.id); !strings.Contains(s, "standin heard: moor answer to ask "+id+": howdy ⏎ please") {
		t.Errorf("the terminal shows:\n%s", s)
	}
	eventually(t, time.Minute, "the task running again", taskIs(t, l.db, l.id, domain.Running))
	l.cancel(t)
}

// An agent that asked may carry on while the answer is owed: its waiting task keeps its Boxes and its shell.
func TestAWaitingTasksAgentKeepsWorkingInMain(t *testing.T) {
	l := newNamedBoxTask(t)
	desk := l.name("desk")
	got := playTools(t, desk, call("ask", map[string]any{"question": "Which port?"})+call("box_start", map[string]any{"name": "main"})+
		call("box_exec", map[string]any{"name": "main", "command": "echo in-main"})+held, 3)
	wantText(t, "ask", got[0], `^Asked as ask \d+\.`)
	wantText(t, "box_start main", got[1], `^main (ready in|already running)`)
	wantText(t, "box_exec main", got[2], `^in-main\nexit 0 after \d+s\n$`)
	if !taskIs(t, l.db, l.id, domain.Waiting)() {
		t.Fatal("the task is not waiting after its ask")
	}
	if out, errOut, code := deskShell(desk, "echo shell-in-main"); code != 0 || out != "shell-in-main\n" {
		t.Errorf("a shell command exited %d with %q: %s", code, out, errOut)
	}
	l.cancel(t)
}
