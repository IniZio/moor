package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// headerSignIn reads the person from the user header, as behind the sign-in proxy the automation user agent signs in to.
func headerSignIn(c *config) { c.signIn = signInConfig{mode: signInHeader} }

// specHeldOutRig is a saved version of the dependency check, its held-out run started by the save.
type specHeldOutRig struct {
	*tryRig
	hook *hookRig
	// do calls the portal as the person who saved the version.
	do    func(req) reply
	run   domain.HeldOutRun
	byArm map[domain.TryArm]domain.Task
}

func putDepSpec(base int, text string) req {
	b, _ := json.Marshal(map[string]any{"base": base, "text": text, "note": "majors first"})
	return req{method: http.MethodPut, path: "/api/task-specs/" + depSlug, json: true, body: string(b)}
}

// saveMajorsFirst saves v2 of the dependency check, majors first, over the imported v1, with the held-out set naming
// one case of it.
func saveMajorsFirst(t *testing.T, opts ...func(*config)) *specHeldOutRig {
	t.Helper()
	r := newTryRigWith(t, heldOutFixture, append([]func(*config){specsInMoor}, opts...)...)
	do := func(q req) reply { q.person = homeWriter.Login; return r.app.do(q) }
	if r.cfg.signIn.mode != signInHeader {
		do = r.as(homeWriter).call
	}
	do(putDepSpec(1, depMajors)).has(t, http.StatusOK, `"version":2`)
	_, db := r.app.tasks()
	runs, err := db.PendingHeldOuts(context.Background())
	if err != nil || len(runs) != 1 || len(runs[0].Tries) != 1 {
		t.Fatalf("held-out runs %+v, %v, want one of one Try", runs, err)
	}
	if s := runs[0].Spec; s == nil || *s != (domain.HeldOutSpec{File: depFile, From: 1, To: 2}) {
		t.Fatalf("the held-out run tries %+v, want %s v2 against v1", s, depFile)
	}
	try, err := db.LoadTry(context.Background(), runs[0].Tries[0])
	if err != nil {
		t.Fatal(err)
	}
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
	byArm := map[domain.TryArm]domain.Task{}
	for _, tt := range try.Tasks {
		byArm[tt.Arm] = h.load(string(tt.Task))
	}
	if len(byArm) != 2 || byArm[domain.ArmCand].SpecVersion != 2 || byArm[domain.ArmBase].SpecVersion != 1 {
		t.Fatalf("the held-out arms ran %+v, want v2 against v1", byArm)
	}
	return &specHeldOutRig{tryRig: r, hook: h, do: do, run: runs[0], byArm: byArm}
}

// end ends both arms with their lines and judges the run.
func (r *specHeldOutRig) end(cand, base string) {
	r.t.Helper()
	r.hook.ended(string(r.byArm[domain.ArmCand].ID), cand)
	r.hook.ended(string(r.byArm[domain.ArmBase].ID), base)
	r.portal.heldOut.judge(context.Background())
}

// lose ends v2's arm failed and v1's passed, and gives the one ask the loss raised on v2's own task.
func (r *specHeldOutRig) lose() domain.Ask {
	r.t.Helper()
	r.end("Fail: the lock file was not read", "Pass: two majors bumped")
	asks := r.candAsks()
	if len(asks) != 1 {
		r.t.Fatalf("asks of the candidate task %+v, want one revert", asks)
	}
	return asks[0]
}

func (r *specHeldOutRig) candAsks() []domain.Ask {
	r.t.Helper()
	_, db := r.app.tasks()
	asks, err := db.Asks(context.Background(), r.byArm[domain.ArmCand].ID)
	if err != nil {
		r.t.Fatal(err)
	}
	return asks
}

func answerReq(task domain.TaskID, ask int64, answer string) req {
	return req{method: http.MethodPost, path: "/api/tasks/" + string(task) + "/asks/" + strconv.FormatInt(ask, 10) + "/answer", json: true, body: `{"answer":"` + answer + `"}`}
}

func (r *specHeldOutRig) latest() domain.SettingsVersion {
	r.t.Helper()
	v, err := r.app.store().LatestTaskSpec(context.Background(), depFile)
	if err != nil {
		r.t.Fatal(err)
	}
	return v
}

func TestSavingATaskSpecVersionStartsItsHeldOutRunAsThePersonWhoSavedIt(t *testing.T) {
	t.Parallel()
	r := saveMajorsFirst(t)
	saver := r.latest().SavedBy
	for arm, tk := range r.byArm {
		if tk.StartedBy != saver || !tk.Measured() {
			t.Errorf("the %s arm started by %q, measured %v, want %q who saved v2", arm, tk.StartedBy, tk.Measured(), saver)
		}
	}
	if r.byArm[domain.ArmCand].Prompt != majorsFirst {
		t.Errorf("the candidate ran %q, want v2", r.byArm[domain.ArmCand].Prompt)
	}
}

func TestSavingATaskSpecWhileSpecsAreReadFromTheHomeStartsNoHeldOutRun(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, heldOutFixture)
	mia := r.as(homeWriter)
	mia.call(putDepSpec(0, dependencySpec)).has(t, http.StatusOK, `"version":1`)
	mia.call(putDepSpec(1, depMajors)).has(t, http.StatusOK, `"version":2`)
	_, db := r.app.tasks()
	if runs, err := db.PendingHeldOuts(context.Background()); err != nil || len(runs) != 0 {
		t.Fatalf("held-out runs %+v, %v, want none", runs, err)
	}
	if ids := r.ids(); len(ids) != 0 {
		t.Fatalf("tasks %v, want none", ids)
	}
}

// A loss raises one revert ask on the run's own candidate task, which ended: it shows on that task's page and in
// ask_list, and Apply puts the prior version's text back as a new version, with nothing owed to an agent.
func TestAHeldOutLossOfASavedVersionAsksOnItsCandidateTaskAndApplyRevertsIt(t *testing.T) {
	t.Parallel()
	r := saveMajorsFirst(t)
	a := r.lose()
	cand := r.byArm[domain.ArmCand]
	if a.Kind != domain.AskSpecRevert || a.Spec == nil || *a.Spec != (domain.SpecChange{File: depFile, Base: 2, Text: dependencySpec}) ||
		!strings.HasPrefix(a.Text, "Held-out lost: put "+depFile+" back to v1?") || strings.Join(a.Options, ",") != "Apply,Drop" {
		t.Fatalf("the revert ask %+v", a)
	}
	if got := r.hook.load(string(cand.ID)); got.State.Live() {
		t.Fatalf("the candidate task is %s, want it ended", got.State)
	}
	mia := r.as(homeWriter)
	mia.call(get("", "/tasks/"+string(cand.ID))).has(t, http.StatusOK, "Held-out lost: put "+depFile+" back to v1?", "Apply", "Drop")
	text, isErr := toolText(t, r.app.do(personCall(mia.session(), "ask_list", map[string]any{"task": string(cand.ID)})))
	if isErr || !strings.HasPrefix(text, "ask "+strconv.FormatInt(a.ID, 10)+"\tproposal\topen\n> Held-out lost") || !strings.Contains(text, `options: "Apply" | "Drop"`) {
		t.Fatalf("ask_list says %q (error %v), want the revert open", text, isErr)
	}

	mia.call(answerReq(cand.ID, a.ID, "Apply")).has(t, http.StatusOK, `"answer":"Apply"`)
	if v := r.latest(); v.N != 3 || v.Text != dependencySpec {
		t.Fatalf("the spec is v%d %q, want v3 with v1's text", v.N, v.Text)
	}
	if got := r.candAsks()[0]; !got.Answered || got.Decision != "" || got.Delivery != domain.AnswerNotNeeded {
		t.Fatalf("the applied ask %+v, want it answered with nothing owed to an agent", got)
	}
	mia.call(answerReq(cand.ID, a.ID, "Apply")).has(t, http.StatusConflict, "answered already")
}

// The reverted-to text was the baseline the loss was judged against, so the version Apply saves starts no held-out run,
// else a revert and a re-revert could ask in turn.
func TestApplyingAHeldOutRevertStartsNoHeldOutRun(t *testing.T) {
	t.Parallel()
	r := saveMajorsFirst(t)
	a := r.lose()
	before := len(r.ids())
	r.as(homeWriter).call(answerReq(r.byArm[domain.ArmCand].ID, a.ID, "Apply")).has(t, http.StatusOK, `"answer":"Apply"`)
	if v := r.latest(); v.N != 3 || v.Text != dependencySpec {
		t.Fatalf("the spec is v%d %q, want v3 with v1's text", v.N, v.Text)
	}
	_, db := r.app.tasks()
	if runs, err := db.PendingHeldOuts(context.Background()); err != nil || len(runs) != 0 {
		t.Fatalf("held-out runs %+v, %v after the revert, want none", runs, err)
	}
	if ids := r.ids(); len(ids) != before {
		t.Fatalf("tasks %v after the revert, want the %d there were", ids, before)
	}
}

// An agent's proposal is a new text, so the version its Apply saves is tried on the held-out set as a save is.
func TestApplyingASpecProposalStartsTheNewVersionsHeldOutRun(t *testing.T) {
	t.Parallel()
	r := saveMajorsFirst(t)
	cand := r.byArm[domain.ArmCand]
	_, db := r.app.tasks()
	propose, err := db.AddAsk(context.Background(), domain.Ask{
		Task: cand.ID, Key: "p1", Kind: domain.AskPropose, Text: "Majors last",
		Spec: &domain.SpecChange{File: depFile, Base: 2, Text: dependencySpec}, Change: "/tasks/" + string(cand.ID),
	})
	if err != nil {
		t.Fatal(err)
	}
	r.do(answerReq(cand.ID, propose.ID, "Apply")).has(t, http.StatusOK, `"answer":"Apply"`)
	runs, err := db.PendingHeldOuts(context.Background())
	if err != nil || len(runs) != 2 {
		t.Fatalf("held-out runs %+v, %v, want v2's and v3's", runs, err)
	}
	if s := runs[1].Spec; s == nil || *s != (domain.HeldOutSpec{File: depFile, From: 2, To: 3}) {
		t.Fatalf("the new held-out run tries %+v, want %s v3 against v2", s, depFile)
	}
}

func TestDroppingAHeldOutRevertKeepsTheSavedVersion(t *testing.T) {
	t.Parallel()
	r := saveMajorsFirst(t)
	a := r.lose()
	r.as(homeWriter).call(answerReq(r.byArm[domain.ArmCand].ID, a.ID, "Drop")).has(t, http.StatusOK, `"answer":"Drop"`)
	if v := r.latest(); v.N != 2 || v.Text != depMajors {
		t.Fatalf("the spec is v%d %q, want v2 kept", v.N, v.Text)
	}
	if got := r.candAsks()[0]; !got.Answered || got.Answer != "Drop" {
		t.Fatalf("the dropped ask %+v", got)
	}
}

func TestAHeldOutWinOfASavedVersionAsksNoOne(t *testing.T) {
	t.Parallel()
	r := saveMajorsFirst(t)
	r.end("Pass: two majors bumped", "Pass: two majors bumped")
	if asks := r.candAsks(); len(asks) != 0 {
		t.Fatalf("asks %+v, want none", asks)
	}
	_, db := r.app.tasks()
	if runs, err := db.PendingHeldOuts(context.Background()); err != nil || len(runs) != 0 {
		t.Fatalf("pending held-out runs %+v, %v, want the run judged", runs, err)
	}
}

// Only a person decides the revert, and the ended task exception is the revert's alone: a spec proposal on an ended
// task is still refused.
func TestTheAutomationUserCannotApplyAHeldOutRevertAndOtherAsksOfAnEndedTaskStayRefused(t *testing.T) {
	t.Parallel()
	r := saveMajorsFirst(t, headerSignIn)
	a := r.lose()
	cand := r.byArm[domain.ArmCand]
	byAgent := answerReq(cand.ID, a.ID, "Apply")
	byAgent.person = "agent"
	r.app.do(byAgent).has(t, http.StatusConflict, "a person decides a proposal")
	if v := r.latest(); v.N != 2 {
		t.Fatalf("the spec is v%d after the automation user's Apply, want v2", v.N)
	}
	_, db := r.app.tasks()
	propose, err := db.AddAsk(context.Background(), domain.Ask{
		Task: cand.ID, Key: "p1", Kind: domain.AskPropose, Text: "Majors last",
		Spec: &domain.SpecChange{File: depFile, Base: 2, Text: dependencySpec}, Change: "/tasks/" + string(cand.ID),
	})
	if err != nil {
		t.Fatal(err)
	}
	r.do(answerReq(cand.ID, propose.ID, "Apply")).has(t, http.StatusConflict, "so its spec takes no change")
	if v := r.latest(); v.N != 2 {
		t.Fatalf("the spec is v%d after an Apply on an ended task, want v2", v.N)
	}
}
