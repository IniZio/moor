package domain_test

import (
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// A page that lists a task's outputs and its check reads them back in the order the file declares them.
func TestDeclaredListsItsOutputsColumnsAndCheckForAReader(t *testing.T) {
	d := sectionThree(t)
	var names []string
	var cols [][]string
	for _, o := range d.Outputs() {
		names = append(names, o.Name())
		cols = append(cols, o.ColumnNames())
	}
	if want := []string{"report", "cases"}; !reflect.DeepEqual(names, want) {
		t.Errorf("outputs %v, want %v", names, want)
	}
	if want := [][]string{nil, {"case", "evidence", "result", "reason"}}; !reflect.DeepEqual(cols, want) {
		t.Errorf("columns %v, want %v", cols, want)
	}
	if out, col, ok := d.CheckFrom(); !ok || out != "cases" || col != "result" {
		t.Errorf("check from %q %q %v, want cases result", out, col, ok)
	}
	if _, _, ok := declared(t, casesDecl(), "").CheckFrom(); ok {
		t.Error("a declaration with no check names a check column")
	}
	if got := (domain.Declared{}).Outputs(); len(got) != 0 {
		t.Errorf("nothing declared lists %d outputs", len(got))
	}
}
