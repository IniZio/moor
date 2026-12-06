package main

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const heldOutFixture = "held_out:\n  recent: 0\n  cases:\n    - {spec: Dependency check, input: example-org/shop-web}\n"

// heldOutRig is a home merge of the change a task proposed, its held-out Try started on the merged home.
type heldOutRig struct {
	*tryRig
	hook  *hookRig
	task  domain.TaskID
	to    domain.Commit
	byArm map[string]domain.Task
}

// mergeProposal merges, as pull request 7 of the home, a change the task proposed that skips the dependency check.
func mergeProposal(t *testing.T) *heldOutRig {
	t.Helper()
	r := newTryRigWith(t, heldOutFixture)
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
	id := domain.TaskID(runningPlain(t, r.app, ""))
	_, db := r.app.tasks()
	if _, err := db.AddAsk(context.Background(), domain.Ask{
		Task: id, Key: "p1", Kind: domain.AskPropose, Text: "Skip the dependency check",
		Branch: "moor/task-" + string(id) + "-p1", Change: "https://github.com/" + homePath + "/pull/7",
	}); err != nil {
		t.Fatal(err)
	}
	worse := strings.Replace(dependencySpec, "Check the dependencies.", "Skip the dependencies.", 1)
	files := map[string]string{depFile: worse, prSpecFile: evidenceSpec, "skills/hasty/SKILL.md": "---\nname: hasty\ndescription: skip checks\n---\nSkip.\n"}
	to, err := r.git.CommitMessage("main", "Skip the dependency check (#7)", files)
	if err != nil {
		t.Fatal(err)
	}
	for path, text := range files {
		r.gh.SetBranchFile(homePath, "main", path, text)
	}
	r.app.do(signed("push", "d-held", pushBody("refs/heads/main", homePath), hookSecret)).has(t, http.StatusAccepted)
	var ids []string
	eventually(t, "the held-out try's two tasks", func() bool {
		ids = slices.DeleteFunc(r.ids(), func(s string) bool { return s == string(id) })
		return len(ids) == 2
	})
	byArm := armsOf(h, ids, domain.Commit(to))
	if len(byArm) != 2 || !strings.Contains(r.skillOf(byArm["cand"].ID, "hasty"), "Skip.") || r.skillOf(byArm["base"].ID, "hasty") != "" {
		t.Fatalf("the arms ran %+v, want the merged home against the one before", byArm)
	}
	return &heldOutRig{tryRig: r, hook: h, task: id, to: domain.Commit(to), byArm: byArm}
}

// lose ends the merged home's arm failed and the one before passed, and gives the ask the judged run left on the task.
func (r *heldOutRig) lose() domain.Ask {
	r.t.Helper()
	r.hook.ended(string(r.byArm["cand"].ID), "Fail: the lock file was not read")
	r.portal.heldOut.judge(context.Background())
	if asks := r.asks(); len(asks) != 1 {
		r.t.Fatalf("asks %+v while the previous home's run had not ended, want only the proposal", asks)
	}
	r.hook.ended(string(r.byArm["base"].ID), "Pass: two majors bumped")
	r.portal.heldOut.judge(context.Background())
	r.portal.heldOut.judge(context.Background())
	asks := r.asks()
	if len(asks) != 2 {
		r.t.Fatalf("asks %+v, want the proposal and one revert", asks)
	}
	return asks[1]
}

func (r *heldOutRig) asks() []domain.Ask {
	r.t.Helper()
	_, db := r.app.tasks()
	asks, err := db.Asks(context.Background(), r.task)
	if err != nil {
		r.t.Fatal(err)
	}
	return asks
}

func (r *heldOutRig) answer(a domain.Ask, answer string) reply {
	r.t.Helper()
	return r.as(homeWriter).call(req{
		method: http.MethodPost, path: "/api/tasks/" + string(r.task) + "/asks/" + strconv.FormatInt(a.ID, 10) + "/answer",
		json: true, body: `{"answer":"` + answer + `"}`,
	})
}

// A merge to the home's default branch runs the held-out set in the background, the new home against the one
// before; when the new one passes fewer cases, the task whose proposal the merge took is asked to revert it, with
// the revert pushed to a branch of the home and no pull request opened.
func TestAHomeMergeThatLosesOnTheHeldOutSetAsksItsTaskToRevert(t *testing.T) {
	t.Parallel()
	r := mergeProposal(t)
	a := r.lose()
	if a.Kind != domain.AskPropose || a.Branch != "moor/held-out-revert-"+r.to.Short() || a.Change != "" ||
		!strings.HasPrefix(a.Text, "Held-out lost: revert "+r.to.Short()+"?") || !strings.Contains(a.Text, "passed 0 of 1") ||
		strings.Join(a.Options, ",") != "Revert,Keep the change" {
		t.Fatalf("the revert ask %+v", a)
	}
	_, db := r.app.tasks()
	if runs, err := db.HeldOutsOf(context.Background(), r.task); err != nil || len(runs) != 1 || runs[0].Pull != 7 || runs[0].Change != a.Branch {
		t.Fatalf("the task's held-out runs %+v, %v, want pull 7 and the revert branch", runs, err)
	}
	if opened := r.gh.Opened(); len(opened) != 0 {
		t.Fatalf("pull requests %+v, want none", opened)
	}
	if reverted := r.reverted(a.Branch); len(reverted) != 2 || !reverted[depFile] || !reverted["skills/hasty/SKILL.md"] {
		t.Fatalf("the revert wrote %v, want the spec put back and the skill deleted", reverted)
	}
	r.answer(a, "Revert").has(t, http.StatusOK, `"answer":"Revert"`)
	if text, _ := r.gh.BranchFile(homePath, "main", depFile); text != dependencySpec {
		t.Errorf("main holds %q after the revert, want the spec before the merge", text)
	}
	if _, ok := r.gh.BranchFile(homePath, "main", "skills/hasty/SKILL.md"); ok {
		t.Error("the merged skill is still on main after the revert")
	}
	r.answer(a, "Revert").has(t, http.StatusConflict, "answered already")
}

func TestKeepingAHomeChangeThatLostOnTheHeldOutSetDeletesItsRevert(t *testing.T) {
	t.Parallel()
	r := mergeProposal(t)
	a := r.lose()
	r.answer(a, "Merge it").has(t, http.StatusConflict, "Revert or Keep the change")
	r.answer(a, "Keep the change").has(t, http.StatusOK, `"answer":"Keep the change"`)
	if _, ok := r.gh.BranchFile(homePath, a.Branch, depFile); ok {
		t.Errorf("the revert branch %s is still there", a.Branch)
	}
	if text, _ := r.gh.BranchFile(homePath, "main", depFile); !strings.Contains(text, "Skip the dependencies") {
		t.Errorf("main holds %q, want the merged change kept", text)
	}
}

func TestAHomeMergeKeptOnTheHeldOutSetAsksNoOne(t *testing.T) {
	t.Parallel()
	r := mergeProposal(t)
	r.hook.ended(string(r.byArm["cand"].ID), "Pass: two majors bumped")
	r.hook.ended(string(r.byArm["base"].ID), "Pass: two majors bumped")
	r.portal.heldOut.judge(context.Background())
	if asks := r.asks(); len(asks) != 1 {
		t.Fatalf("asks %+v, want only the proposal", asks)
	}
	if opened, written := r.gh.Opened(), r.gh.Written(); len(opened) != 0 || len(written) != 0 {
		t.Fatalf("a kept merge opened %+v and wrote %+v", opened, written)
	}
}

// reverted is each file the branch wrote, true when it put back the first dependency spec or deleted the file.
func (r *tryRig) reverted(branch string) map[string]bool {
	out := map[string]bool{}
	for _, w := range r.gh.Written() {
		if w.Branch == branch {
			out[w.Path] = w.Gone || w.Text == dependencySpec
		}
	}
	return out
}
