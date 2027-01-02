package domain_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestSetupEndOfReadsTheLastEndOfTheNamedBoxsSetup(t *testing.T) {
	row := func(kind domain.EventKind, data any) domain.EventRow {
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		return domain.EventRow{Kind: kind, Data: raw}
	}
	starts := func(name domain.BoxName) domain.EventRow {
		return row(domain.KindBox, domain.BoxData{Name: name.Field(), State: domain.BoxStarting})
	}
	note := func(phase, detail string) domain.EventRow {
		return row(domain.KindNote, domain.NoteData{Text: domain.NoteText(phase, detail)})
	}
	main, web := starts(domain.MainBox), starts("web")
	running, worked, failed := note(domain.PhaseSetupRunning, "make setup"), note(domain.PhaseSetup, "make setup\nok"), note(domain.PhaseSetupFailed, "make setup\nno")
	good, bad := domain.SetupEnd{Worked: true, Output: "make setup\nok"}, domain.SetupEnd{Output: "make setup\nno"}
	for name, c := range map[string]struct {
		rows  []domain.EventRow
		want  domain.SetupEnd
		known bool
	}{
		"nothing ran":                     {nil, domain.SetupEnd{}, false},
		"still running":                   {[]domain.EventRow{main, running}, domain.SetupEnd{}, false},
		"worked":                          {[]domain.EventRow{main, running, worked}, good, true},
		"failed":                          {[]domain.EventRow{main, running, failed}, bad, true},
		"failed, then worked":             {[]domain.EventRow{main, failed, main, worked}, good, true},
		"worked, then started with none":  {[]domain.EventRow{main, worked, main}, good, true},
		"only another Box's setup worked": {[]domain.EventRow{main, failed, web, worked}, bad, true},
		"only another Box ran one":        {[]domain.EventRow{web, worked}, domain.SetupEnd{}, false},
	} {
		if got, known := domain.SetupEndOf(c.rows, domain.MainBox); got != c.want || known != c.known {
			t.Errorf("%s: %+v, %v, want %+v, %v", name, got, known, c.want, c.known)
		}
	}
}

func TestSetupFailureKeepsTheLastLinesUnderItsHead(t *testing.T) {
	head, detail := domain.ReasonHead(domain.SetupFailure(strings.Repeat("early\n", 40) + "E: no package left-pad\n"))
	lines := strings.Split(detail, "\n")
	if head != "setup failed" || len(lines) != domain.SetupFailureLines || lines[len(lines)-1] != "E: no package left-pad" {
		t.Errorf("head %q, detail %q", head, detail)
	}
}
