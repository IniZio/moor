package main

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const heldOutFixture = "held_out:\n  recent: 0\n  cases:\n    - {spec: Dependency check, input: example-org/shop-web}\n"

// A merge to the home's default branch runs the held-out set in the background, the new home against the one
// before; when the new one passes fewer cases, a pull request on the home puts back what the merge changed.
func TestAHomeMergeThatLosesOnTheHeldOutSetOpensItsRevert(t *testing.T) {
	r := newTryRigWith(t, heldOutFixture)
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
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
	eventually(t, "the held-out try's two tasks", func() bool { ids = r.ids(); return len(ids) == 2 })
	byArm := armsOf(h, ids, domain.Commit(to))
	if len(byArm) != 2 || !strings.Contains(byArm["cand"].Prompt, "Skip the dependencies") {
		t.Fatalf("the arms ran %+v, want the merged home against the one before", byArm)
	}
	h.ended(string(byArm["cand"].ID), "Fail: the lock file was not read")
	r.portal.heldOut.judge(context.Background())
	if len(r.gh.Opened()) != 0 {
		t.Fatal("a revert opened while the previous home's run had not ended")
	}
	h.ended(string(byArm["base"].ID), "Pass: two majors bumped")
	r.portal.heldOut.judge(context.Background())
	r.portal.heldOut.judge(context.Background())
	opened := r.gh.Opened()
	if len(opened) != 1 || !strings.HasPrefix(opened[0].Title, "Revert home "+domain.Commit(to).Short()) || !strings.Contains(opened[0].Body, "passed 0 of 1") {
		t.Fatalf("pull requests %+v, want one revert", opened)
	}
	if reverted := r.reverted(opened[0].Branch); len(reverted) != 2 || !reverted[depFile] || !reverted["skills/hasty/SKILL.md"] {
		t.Fatalf("the revert wrote %v, want the spec put back and the skill deleted", reverted)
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
