package domain

import (
	"encoding/json"
	"slices"
	"testing"
)

func boxRow(seq int64, name string, state BoxState) EventRow {
	data, _ := json.Marshal(BoxData{Name: name, State: state})
	return EventRow{Seq: seq, Kind: KindBox, Data: data}
}

func listedNames(got []ListedBox) []string {
	var out []string
	for _, b := range got {
		out = append(out, b.SSH())
	}
	return out
}

// A task that has not ended lists every Box it has, main first whatever came first. An ended task lists only the
// Boxes that still run or sleep, and a task that was cancelled lists none.
func TestTheBoxesListShowsEveryBoxOfALiveTaskAndOnlyTheKeptOnesOfAnEndedTask(t *testing.T) {
	both := []EventRow{boxRow(1, "build", BoxStopped), boxRow(2, "", BoxReady), boxRow(3, "build", BoxStopped)}
	for _, tc := range []struct {
		name  string
		state State
		rows  []EventRow
		want  []string
	}{
		{"a running task lists a closed Box too, main first", Running, both, []string{"t7", "t7-build"}},
		{"a done task whose Box sleeps is listed", Done, []EventRow{boxRow(1, "", BoxAsleep)}, []string{"t7"}},
		{"a done task whose Box still runs is listed", Failed, []EventRow{boxRow(1, "", BoxReady)}, []string{"t7"}},
		{"a done task whose Box closed is not", Done, []EventRow{boxRow(1, "", BoxStopped)}, nil},
		{"a done task lists its kept Box and not its closed one", Done, []EventRow{boxRow(1, "build", BoxReady), boxRow(2, "", BoxStopped)}, []string{"t7-build"}},
		{"a done task whose Box failed to start is not listed", Done, []EventRow{boxRow(1, "", BoxFailed)}, nil},
		{"a cancelled task lists none", Cancelled, []EventRow{boxRow(1, "", BoxReady)}, nil},
		{"a task with no Box lists none", Running, nil, nil},
	} {
		got := ListedBoxes([]BoxedTask{{Task: Task{ID: "7", State: tc.state}, Rows: tc.rows}})
		if names := listedNames(got); !slices.Equal(names, tc.want) {
			t.Errorf("%s: listed %v, want %v", tc.name, names, tc.want)
		}
	}
}

// The tasks come newest first and stay in that order, each with its Boxes together.
func TestTheBoxesListKeepsTheOrderOfTheTasks(t *testing.T) {
	ready := []EventRow{boxRow(1, "", BoxReady)}
	got := ListedBoxes([]BoxedTask{
		{Task: Task{ID: "9", State: Running}, Rows: ready},
		{Task: Task{ID: "12", State: Running}, Rows: append(slices.Clone(ready), boxRow(2, "ui", BoxReady))},
	})
	if want := []string{"t9", "t12", "t12-ui"}; !slices.Equal(listedNames(got), want) {
		t.Errorf("listed %v, want %v", listedNames(got), want)
	}
}
