package e2e

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

var secretLib = domain.Repo{Host: "github.com", Path: "example-org/secret-lib"}

func TestForgeCloneChecksOutARepositoryGrantedMidRunBesideTheAgentWithNoBox(t *testing.T) {
	dockerTest(t)
	r, link := startPrefetchRig(t)
	link()
	tasks := personTasks{db: r.db, svc: task.New(r.db, clock{}, standinTasks)}
	id := tasks.start(t, "example-org/shop-app")
	eventually(t, 3*time.Minute, "the task running", taskIs(t, r.db, id, domain.Running))
	all := r.cloneAfterApply(t, id)
	kit := "github.com/example-org/ui-kit is checked out at /workspace/ui-kit at commit " + r.heads["ui-kit"][:12] + "; read its AGENTS.md there if it has one.\n"
	if all[0].error || all[0].text != kit {
		t.Errorf("forge_clone of the submodule ui-kit, in the task's read set, answered %q (error %v), want %q", all[0].text, all[0].error, kit)
	}
	got := all[3]
	want := "github.com/example-org/secret-lib is checked out at /workspace/secret-lib at commit " + r.heads["secret-lib"][:12] + "; read its AGENTS.md there if it has one.\n"
	if got.error || got.text != want {
		t.Errorf("forge_clone after the Apply answered %q (error %v), want %q", got.text, got.error, want)
	}
	if out := r.onDesk(id, "cat /workspace/secret-lib/secret-lib.txt; git -C /workspace/secret-lib rev-parse HEAD"); out != "secret\n"+r.heads["secret-lib"] {
		t.Errorf("the desk reads %q in /workspace/secret-lib, want the file at the recorded commit", out)
	}
	if c := (twoRepoRun{pt: r.pt, id: id}).commits(t)[secretLib.String()]; c != r.heads["secret-lib"] {
		t.Errorf("the run page lists secret-lib at %q, want %s", c, r.heads["secret-lib"])
	}
	if l, err := r.db.Load(context.Background(), id); err != nil || !l.Lock.TreeOf(secretLib) || string(l.Lock.CommitOf(secretLib)) != r.heads["secret-lib"] {
		t.Errorf("the start record holds %+v (%v), want secret-lib's tree at its head", l.Lock, err)
	}
	if out, err := runCmd("docker", "inspect", "-f", "{{.Name}}", r.prefix+"-"+string(id)+"-box"); err == nil {
		t.Errorf("the clone made a Box: %s", out)
	}
	_, err := tasks.svc.Cancel(context.Background(), id)
	must(t, err)
	eventually(t, 2*time.Minute, "the task's containers removed", func() bool { return len(remaining(t, r.prefix+"-")) == 0 })
}

// cloneAfterApply has the stand-in call forge_clone on ui-kit, a submodule in its read set, and on secret-lib, which its
// task may not read, then propose reading secret-lib; a person applies the proposal and the stand-in calls forge_clone
// on secret-lib again. It gives the four answers.
func (r *prefetchRig) cloneAfterApply(t *testing.T, id domain.TaskID) []answer {
	t.Helper()
	ctx := context.Background()
	tk, err := r.db.Load(ctx, id)
	must(t, err)
	own, err := r.db.LatestTaskSpec(ctx, domain.OwnSpecFile(id))
	must(t, err)
	text := strings.Replace(own.Text, "  forge:\n", "  forge:\n    \"example-org/secret-lib\": [read]\n", 1)
	kit := call("forge_clone", map[string]any{"repo": "example-org/ui-kit"})
	clone := call("forge_clone", map[string]any{"repo": "example-org/secret-lib"})
	got := playTools(t, r.desk(id), kit+clone+call("propose", map[string]any{"why": "Read secret-lib\n\nforge_clone was refused.", "task_spec": text})+"wait moor answer to ask\n"+clone+held, 3)
	if lines := domain.ForgeRefusal(secretLib, tk.SpecRef(), "forge_clone", secretLib.String(), tk.ReadListReaches(secretLib)); !got[1].error || got[1].text != lines {
		t.Fatalf("forge_clone before the grant answered %q (error %v), want the four lines %q", got[1].text, got[1].error, lines)
	}
	wantText(t, "propose", got[2], "^Proposed a change to this task's stored prompt over v1\\. ")
	var asks struct {
		Asks []struct {
			ID int64 `json:"id"`
		} `json:"asks"`
	}
	r.pt.call(t, "GET", "/api/tasks/"+string(id)+"/asks", nil, &asks)
	if len(asks.Asks) != 1 {
		t.Fatalf("asks %+v, want the proposal", asks)
	}
	ask := strconv.FormatInt(asks.Asks[0].ID, 10)
	r.pt.call(t, "POST", "/api/tasks/"+string(id)+"/asks/"+ask+"/answer", map[string]string{"answer": "Apply"}, nil)
	standinWait(t, r.desk(id), time.Minute, "the stand-in heard the next step", func() bool {
		return strings.Contains(screen(t, r.pt, id), "Adds read on example-org/secret-lib. Call forge_clone for example-org/secret-lib to check it out at /workspace/secret-lib.")
	})
	var all []answer
	standinWait(t, r.desk(id), 5*time.Minute, "the stand-in's clone after the Apply", func() bool {
		all = answers(playOut(t, r.desk(id)))
		return len(all) >= 4
	})
	if len(all) < 4 {
		t.Fatal(fmt.Sprint("the stand-in made ", len(all), " tool calls"))
	}
	return all
}
