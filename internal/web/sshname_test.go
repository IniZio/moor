package web

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAnSSHNameIsATaskAndOneOfItsBoxes(t *testing.T) {
	for name, want := range map[string]struct {
		id  domain.TaskID
		box domain.BoxName
	}{
		"t12.moor":       {"12", domain.MainBox},
		"t12":            {"12", domain.MainBox},
		"t2571-web.moor": {"2571", "web"},
		"t7-main.moor":   {"7", domain.MainBox},
	} {
		id, box, ok := parseSSHName(name)
		if !ok || id != want.id || box != want.box {
			t.Errorf("%s: %q %q %v, want %q %q", name, id, box, ok, want.id, want.box)
		}
	}
	for _, name := range []string{"", "t.moor", "12.moor", "tx.moor", "t12-.moor", "t12-Web!.moor", "t12.example.com", "t-1.moor", "T12.moor"} {
		if id, box, ok := parseSSHName(name); ok {
			t.Errorf("%s read as task %q Box %q", name, id, box)
		}
	}
}
