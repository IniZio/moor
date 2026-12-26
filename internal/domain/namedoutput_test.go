package domain_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAnOutputNameIsShortPlainText(t *testing.T) {
	for _, ok := range []string{"", "cases", "orders-sample.csv", "Export in use", "報告"} {
		if err := domain.CheckOutputName(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{" cases", "-cases", "a/b", "a\nb", "<b>", strings.Repeat("a", domain.MaxOutputName+1)} {
		if domain.CheckOutputName(bad) == nil {
			t.Errorf("%q passed", bad)
		}
	}
}

func TestAPublishWithNoNameGoesToTheOutputPublishedFirst(t *testing.T) {
	vs := []domain.ResultVersion{{N: 1, Output: "report"}, {N: 2, Output: "Cases"}}
	for name, want := range map[string]string{"": "report", "cases": "Cases", "notes": "notes"} {
		if got := domain.OutputNamed(vs, name); got != want {
			t.Errorf("OutputNamed(%q) = %q, want %q", name, got, want)
		}
	}
	if got := domain.OutputNamed(nil, ""); got != domain.ResultOutput {
		t.Errorf("the first publish with no name = %q", got)
	}
}

func TestOnlyTheMainOutputStandsForTheTask(t *testing.T) {
	vs := []domain.ResultVersion{{N: 1, Output: "report"}, {N: 2, Output: "cases"}, {N: 3, Output: "report"}, {N: 4, Output: "cases"}}
	if v, _ := domain.StandingVersion(vs); v.N != 3 {
		t.Errorf("standing = %d, want 3", v.N)
	}
	if got := domain.OutputRev(vs, 4); got != 2 {
		t.Errorf("version 4 is cases v%d, want v2", got)
	}
	vs[2].WithdrawnBy, vs[0].WithdrawnBy = 5, 5
	if v, ok := domain.StandingVersion(vs); ok {
		t.Errorf("with the report withdrawn, %+v stands for the task", v)
	}
	if got := domain.StandingOutputs(vs); len(got) != 1 || got[0].N != 4 {
		t.Errorf("standing outputs = %+v", got)
	}
}

func TestTheNewestPublishedPageIsOfTheMainOutput(t *testing.T) {
	var rows []domain.EventRow
	for _, d := range []domain.PublishedData{{Version: 1, Line: "old row"}, {Version: 2, Output: "cases", Rev: 1}, {Version: 3, Output: domain.ResultOutput, Rev: 2}, {Version: 4, Output: "cases", Rev: 2}} {
		b, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, domain.EventRow{Kind: domain.KindPublished, Data: b})
	}
	if got := domain.NewestPublished(rows); got.Version != 3 || got.Name() != "v2" {
		t.Errorf("newest = version %d, %s", got.Version, got.Name())
	}
}
