package yamlfile_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// publishDecidedByColumns checks that what the file says of each column decides what a publish may hold.
func publishDecidedByColumns(t *testing.T, d domain.Declared) {
	t.Helper()
	has := func(p string) bool { return p == "shots/a.png" }
	for _, c := range []struct{ name, rows, refused string }{
		{"a good table", `[{"case":"login","evidence":["shots/a.png"],"result":"Pass"},{"case":"pay","result":"Blocked","reason":"no card"},{"case":"cart","result":"Fail"}]`, ""},
		{"blocked needs a reason", `[{"case":"pay","result":"Blocked"}]`, "row 1 has no reason, which is required when result is Blocked"},
		{"pass needs evidence", `[{"case":"pay","result":"Pass"}]`, "row 1 has no evidence, which is required when result is Pass"},
		{"a case is unique", `[{"case":"pay","result":"Fail"},{"case":"pay","result":"Fail"}]`, "each case is unique"},
		{"a word the file does not list", `[{"case":"pay","result":"Maybe"}]`, "is not one of Pass, Looks off, Fail, Blocked"},
	} {
		checked, err := d.Check("cases", "cases.json", []byte(c.rows), has, []string{"report"})
		switch {
		case c.refused == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.refused == "" && len(checked.Cases) != 3:
			t.Errorf("%s: %d cases, want 3", c.name, len(checked.Cases))
		case c.refused != "" && (!errors.Is(err, domain.ErrBadOutput) || !strings.Contains(err.Error(), c.refused)):
			t.Errorf("%s: got %v, want it to say %q", c.name, err, c.refused)
		}
	}
}
