package web

import (
	"strconv"

	"github.com/IniZio/moor/internal/domain"
)

// armTasksView is the head of a task of a Try's arm and the panel of the arm's tasks. Try is empty when no Try is known.
type armTasksView struct {
	Try, Arm, Case string
	// Sum is the count of tasks, then their steps and tokens when any task has usage: "3 · 112 steps · 141k".
	Sum  string
	Rows []armTaskRow
}

// armTaskRow is one task of the arm. Cost is empty when the task has no usage.
type armTaskRow struct {
	ID, Name string
	Depth    int
	Cost     string
}

// armTasksOf draws the tasks of an arm, in the order of tree, each with what it cost. Try is left out when the Try of the
// arm is not known.
func armTasksOf(of domain.ArmOfTry, known bool, tree []domain.ArmTask, usage map[domain.TaskID]domain.Usage) armTasksView {
	v := armTasksView{Arm: string(of.Arm), Case: of.Case, Rows: make([]armTaskRow, len(tree))}
	if known {
		v.Try = strconv.FormatInt(int64(of.Try), 10)
	}
	var sum domain.Usage
	spent := false
	for i, t := range tree {
		v.Rows[i] = armTaskRow{ID: string(t.ID), Name: taskTitle(t.Task), Depth: t.Depth}
		if u, ok := usage[t.ID]; ok {
			v.Rows[i].Cost = costOf(u)
			sum.Steps, sum.Tokens, spent = sum.Steps+u.Steps, sum.Tokens+u.Tokens, true
		}
	}
	v.Sum = strconv.Itoa(len(tree))
	if spent {
		v.Sum += " · " + costOf(sum)
	}
	return v
}

// costOf words the steps and tokens a task spent: "58 steps · 70k".
func costOf(u domain.Usage) string { return plural(u.Steps, "step") + " · " + tokenCount(u.Tokens) }
