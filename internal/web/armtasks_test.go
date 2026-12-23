package web

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// armTask is a task of the arm made at second n, started by parent, or by no task when parent is empty.
func armTask(id, name string, parent domain.TaskID, n int64) domain.Task {
	t := domain.Task{ID: domain.TaskID(id), ArmRun: "2028", Spec: &domain.Spec{Name: domain.SpecName(name)}, CreatedAt: time.Unix(n, 0)}
	if parent != "" {
		ctx, _ := json.Marshal(domain.TaskStartContext{Parent: parent})
		t.Event = &domain.Event{Source: domain.TaskSource, Context: ctx}
	}
	return t
}

// threeArmTasks are the arm's first task, one it started and one that one started. The ids are not in the order of
// the tree: the second task of the tree has the highest id.
func threeArmTasks() []domain.ArmTask {
	return domain.ArmTree([]domain.Task{
		armTask("2028", "Regression check", "", 1),
		armTask("2040", "Project map", "2028", 2),
		armTask("2035", "Regression check", "2040", 3),
	})
}

var armOf188 = domain.ArmOfTry{Try: 188, Arm: domain.ArmCand, Case: "https://github.com/acme/shop/pull/129"}

func usages(us ...domain.Usage) map[domain.TaskID]domain.Usage {
	out := map[domain.TaskID]domain.Usage{}
	for i, id := range []domain.TaskID{"2028", "2040", "2035"} {
		if i < len(us) && us[i] != (domain.Usage{}) {
			out[id] = us[i]
		}
	}
	return out
}

// rowsOf cuts the panel into the html of its rows, one for each task.
func rowsOf(t *testing.T, v armTasksView) []string {
	t.Helper()
	return strings.Split(renderOf(t, armTasksPanel(v)), "<li")[1:]
}

func TestTheRowsComeInTheOrderOfTheTreeWithTheirDepth(t *testing.T) {
	v := armTasksOf(armOf188, true, threeArmTasks(), nil)
	var ids []string
	var depths []int
	for _, r := range v.Rows {
		ids, depths = append(ids, r.ID), append(depths, r.Depth)
	}
	if !slices.Equal(ids, []string{"2028", "2040", "2035"}) || !slices.Equal(depths, []int{0, 1, 2}) {
		t.Fatalf("rows %v at depths %v, want 2028 2040 2035 at 0 1 2: the tree, not the order of the ids", ids, depths)
	}
	if v.Rows[0].Name != "Regression check" || v.Rows[1].Name != "Project map" {
		t.Errorf("names = %q and %q, want those of their saved tasks", v.Rows[0].Name, v.Rows[1].Name)
	}
}

func TestEachRowLinksItsOwnTaskIsIndentedByItsDepthAndHasTheArrowBelowTheFirstTask(t *testing.T) {
	v := armTasksOf(armOf188, true, threeArmTasks(), nil)
	ids := []string{"2028", "2040", "2035"}
	rows := rowsOf(t, v)
	if len(rows) != 3 {
		t.Fatalf("%d rows drawn, want 3", len(rows))
	}
	for i, id := range ids {
		if !strings.Contains(rows[i], `href="/tasks/`+id+`"`) || !strings.Contains(rows[i], "#"+id) {
			t.Errorf("row %d does not link #%s to /tasks/%s: %s", i, id, id, rows[i])
		}
		if has := strings.Contains(rows[i], "↳"); has != (i > 0) {
			t.Errorf("row %d has the arrow = %v, want %v: only the rows below the first task have it", i, has, i > 0)
		}
		if want := "--d:" + string(rune('0'+i)); !strings.Contains(rows[i], want) {
			t.Errorf("row %d is not indented by %d steps (no %q): %s", i, i, want, rows[i])
		}
	}
}

func TestTheSumAddsTheStepsAndTokensOfAllTheTasksAndEachRowHasItsOwnCost(t *testing.T) {
	use := usages(domain.Usage{Steps: 58, Tokens: 70000}, domain.Usage{Steps: 31, Tokens: 44000}, domain.Usage{Steps: 23, Tokens: 27000})
	v := armTasksOf(armOf188, true, threeArmTasks(), use)
	if v.Sum != "3 · 112 steps · 141k" {
		t.Errorf("sum = %q, want 3 · 112 steps · 141k", v.Sum)
	}
	var costs []string
	for _, r := range v.Rows {
		costs = append(costs, r.Cost)
	}
	if want := []string{"58 steps · 70k", "31 steps · 44k", "23 steps · 27k"}; !slices.Equal(costs, want) {
		t.Errorf("costs = %q, want %q", costs, want)
	}
	html := renderOf(t, armTasksPanel(v))
	for _, want := range []string{"<b>Tasks</b>", "3 · 112 steps · 141k", "58 steps · 70k", "23 steps · 27k"} {
		if !strings.Contains(html, want) {
			t.Errorf("panel lacks %q", want)
		}
	}
}

func TestATaskWithNoUsageHasNoCostAndStillCountsAndTheSumLeavesOutWhatNoTaskSpent(t *testing.T) {
	use := usages(domain.Usage{Steps: 58, Tokens: 70000}, domain.Usage{}, domain.Usage{Steps: 23, Tokens: 27000})
	v := armTasksOf(armOf188, true, threeArmTasks(), use)
	if v.Sum != "3 · 81 steps · 97k" || v.Rows[1].Cost != "" {
		t.Errorf("sum = %q and the middle cost = %q, want 3 · 81 steps · 97k and none", v.Sum, v.Rows[1].Cost)
	}
	if v := armTasksOf(armOf188, true, threeArmTasks(), nil); v.Sum != "3" || v.Rows[0].Cost != "" {
		t.Errorf("with no usage the sum = %q and the first cost = %q, want 3 and none", v.Sum, v.Rows[0].Cost)
	}
}

func TestOneStepReadsAsOneStepInARowAndInTheSum(t *testing.T) {
	v := armTasksOf(armOf188, true, threeArmTasks(), usages(domain.Usage{Steps: 1, Tokens: 900}))
	if v.Rows[0].Cost != "1 step · 900" || v.Sum != "3 · 1 step · 900" {
		t.Errorf("cost = %q and sum = %q, want 1 step · 900 and 3 · 1 step · 900", v.Rows[0].Cost, v.Sum)
	}
}

func TestTheHeadLinksBackToItsTryAndNamesTheArmAndTheCase(t *testing.T) {
	html := renderOf(t, armHead(armTasksOf(armOf188, true, threeArmTasks(), nil)))
	for _, want := range []string{`href="/tries/188"`, "← Try #188", "cand of https://github.com/acme/shop/pull/129"} {
		if !strings.Contains(html, want) {
			t.Errorf("head lacks %q: %s", want, html)
		}
	}
	other := domain.ArmOfTry{Try: 7, Arm: domain.ArmBase, Case: "acme/docs"}
	if html := renderOf(t, armHead(armTasksOf(other, true, nil, nil))); !strings.Contains(html, `href="/tries/7"`) || !strings.Contains(html, "base of acme/docs") || strings.Contains(html, "188") {
		t.Errorf("the head of Try 7 = %s", html)
	}
}

func TestTheHeadDrawsNothingWhenNoTryIsKnown(t *testing.T) {
	v := armTasksOf(armOf188, false, threeArmTasks(), nil)
	if html := strings.TrimSpace(renderOf(t, armHead(v))); html != "" {
		t.Errorf("head with no Try known = %q, want nothing", html)
	}
	if v.Try != "" || len(v.Rows) != 3 {
		t.Errorf("view = %+v, want no Try and still the three rows", v)
	}
}
